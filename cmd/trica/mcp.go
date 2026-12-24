package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/graalsystems/trica/internal/mcp"
)

const mcpUsage = `usage:
  trica mcp tools --json   (the definitions of the tools of /mcp/desk, ADR 0083)`

// runMCP is "trica mcp tools --json".
func runMCP(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "tools" {
		fmt.Fprintln(stderr, mcpUsage)
		return errors.New("mcp: want tools")
	}
	fs := flag.NewFlagSet("mcp tools", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the definitions as JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if !*asJSON || fs.NArg() > 0 {
		fmt.Fprintln(stderr, mcpUsage)
		return errors.New("mcp tools: want --json and nothing else")
	}
	out, err := mcp.DeskToolDefinitions(ctx)
	if err != nil {
		return err
	}
	_, err = stdout.Write(out)
	return err
}
