package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/collect/runner"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/transport"
)

const sourceUsage = `usage:
  trica source retire KIND:NAME [--reason TEXT] [--config FILE]`

// runSource is "trica source retire": it removes the health record of a source
// that is gone for good, which would otherwise stay stale and keep its alert
// firing. Like the other administration commands, database access is the
// authorisation.
func runSource(ctx context.Context, args []string, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 || args[0] != "retire" {
		fmt.Fprintln(stderr, sourceUsage)
		return errors.New("source: want retire")
	}
	args = args[1:]
	fs := flag.NewFlagSet("source retire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", getenv("TRICA_CONFIG"), "configuration file (YAML)")
	reason := fs.String("reason", "", "why the source is retired, kept in the audit log")
	// The source may come before, between or after the flags; the flag package
	// stops at a positional argument, so parse on from there.
	var sources []string
	for {
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		sources = append(sources, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(sources) != 1 || sources[0] == "" {
		fmt.Fprintln(stderr, sourceUsage)
		return errors.New("source retire: give exactly one source")
	}
	source := sources[0]
	cfg, err := server.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	// A target the server is still configured to run is not gone.
	if f := cfg.Collect.TargetsFile; f != "" {
		targets, err := runner.LoadTargets(f)
		if err != nil {
			return fmt.Errorf("source retire: collect.targets_file %s: %w", f, err)
		}
		for _, t := range targets {
			if t.Source() == source {
				return fmt.Errorf("source retire: %s is a target of %s: remove it there and restart the server first", source, f)
			}
		}
	}
	st, err := openConfigStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	bindings, err := transport.NewRegistry(st.Pool).ValidBindings(ctx, source)
	if err != nil {
		return fmt.Errorf("source retire: %w", err)
	}
	last, err := (&reconcile.Engine{Store: st}).RetireSource(ctx, reconcile.Retirement{
		Source: source, Window: retireWindow, Actor: "cli", Reason: *reason,
	})
	if errors.Is(err, reconcile.ErrNoHealthRecord) {
		return fmt.Errorf("source retire: %s has no health record (never reported, or already retired)", source)
	}
	if err != nil {
		return fmt.Errorf("source retire: %w", err)
	}
	fmt.Fprintf(stderr, "source %s retired (last run %s): health record removed, no claim or object changed\n",
		source, last.UTC().Format(time.RFC3339))
	if len(bindings) > 0 {
		fmt.Fprintf(stderr, "warning: a client certificate is still valid for %s: retiring does not revoke it, "+
			"and the machine holding it can report again\n", strings.Join(bindings, ", "))
	}
	return nil
}

// retireWindow is the silence required before a source can be retired: the
// threshold past which it is stale, or a day for one that declares no interval.
func retireWindow(interval, timeout time.Duration) time.Duration {
	if after := collect.DeclaredStaleAfter(interval, timeout); after > 0 {
		return after
	}
	return collect.UndeclaredQuietFor
}
