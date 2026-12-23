package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/graalsystems/trica/internal/collect"
	_ "github.com/graalsystems/trica/internal/collect/all" // every collector registers itself in an init function
	"github.com/graalsystems/trica/internal/collect/runner"
	"github.com/graalsystems/trica/pkg/sdk"
)

// runCollectorCheck is `trica collector check --targets FILE`: the checks a
// server or a remote collector runs on a targets file before its first run,
// so that a bad option is found in the change that writes it, not by a server
// that no longer starts. It builds every collector (runner.New) and runs none:
// nothing is contacted, no password is read.
func runCollectorCheck(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("collector check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("targets", "", "targets file (YAML) to check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" || fs.NArg() > 0 {
		return errors.New("usage: trica collector check --targets FILE")
	}
	targets, err := runner.LoadTargets(*path)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("targets %s: no target", *path)
	}
	// One runner per target: runner.New stops at the first bad one, and every
	// problem is wanted at once. Duplicates are refused by LoadTargets.
	noop := sdk.EmitterFunc(func(context.Context, *sdk.Batch) error { return nil })
	problems := 0
	for _, t := range targets {
		if _, err := runner.New(runner.Config{Targets: []collect.Target{t}, Emitter: noop, Log: slog.New(slog.DiscardHandler)}); err != nil {
			fmt.Fprintf(stderr, "refused: %s: %v\n", t.Source(), err)
			problems++
		}
	}
	if problems > 0 {
		return fmt.Errorf("targets refused: %d of %d target(s)", problems, len(targets))
	}
	fmt.Fprintf(stdout, "ok: %s\ntargets: %d\n", *path, len(targets))
	return nil
}
