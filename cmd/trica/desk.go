package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/desk"
)

const deskUse = `usage: trica desk check DIR
       trica desk plan DIR --type KEY --requester EMAIL [--filer EMAIL] [--answer FIELD=VALUE]...
       trica desk lock [--check] DIR
       trica desk paths --json`

// runDesk is `trica desk`: the checks of the desk definitions (ADR 0074), made where they
// are changed, and the path list of the portal (ADR 0079). It reads no database and
// contacts no server.
func runDesk(args []string, stdout, stderr io.Writer) error {
	usageError := func() error {
		fmt.Fprintln(stderr, deskUse)
		return errors.New("usage: trica desk check|plan|lock|paths")
	}
	if len(args) == 0 {
		return usageError()
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "check", "plan", "lock":
	case "paths":
		return printPortalPaths(args, stdout, stderr, usageError)
	default:
		return usageError()
	}

	flags := flag.NewFlagSet("desk "+cmd, flag.ContinueOnError)
	flags.SetOutput(stderr)
	var typeKey, requester, filer string
	var verify bool
	answers := answerFlags{}
	switch cmd {
	case "plan":
		flags.StringVar(&typeKey, "type", "", "key of the request type")
		flags.StringVar(&requester, "requester", "", "e-mail of the person the request is for")
		flags.StringVar(&filer, "filer", "", "e-mail of the person who files it, when it is not the requester")
		flags.Var(answers, "answer", "an answer of the form, FIELD=VALUE (repeatable)")
	case "lock":
		flags.BoolVar(&verify, "check", false, "verify desk.lock instead of writing it")
	}
	// The directory may stand before the flags or after them.
	path := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		path, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	rest := flags.Args()
	if path == "" && len(rest) > 0 {
		path, rest = rest[0], rest[1:]
	}
	if path == "" || len(rest) > 0 || (cmd == "plan" && (typeKey == "" || requester == "")) {
		return usageError()
	}

	bundle, files, err := desk.ReadPath(path)
	if err == nil {
		err = bundle.Validate()
	}
	if err != nil {
		problems := strings.Split(err.Error(), "\n")
		for _, p := range problems {
			fmt.Fprintln(stderr, "refused:", p)
		}
		return fmt.Errorf("desk definitions refused: %d problem(s)", len(problems))
	}

	switch cmd {
	case "plan":
		if filer == "" {
			filer = requester
		}
		plan, err := bundle.Plan(typeKey, requester, filer, answers)
		if err != nil {
			return err
		}
		printPlan(stdout, plan)
	case "lock":
		return lockDesk(bundle, path, verify, stdout)
	default:
		fmt.Fprintf(stdout, "ok: %s\nrevision: %d\ntypes: %d\ngroups: %d\ncatalogs: %d\nproviders: %d\n",
			strings.Join(files, ", "), bundle.Revision, len(bundle.Types), len(bundle.Groups), len(bundle.Catalogs), len(bundle.Providers))
	}
	return nil
}

// printPortalPaths is `trica desk paths --json`: what the portal listener serves, for
// whoever routes a public name to it to compare with what they route. JSON is its only
// form: it is read by the tests of a deployment.
func printPortalPaths(args []string, stdout, stderr io.Writer, usageError func() error) error {
	flags := flag.NewFlagSet("desk paths", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "print the list as JSON (required)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !*asJSON || flags.NArg() > 0 {
		return usageError()
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(api.PortalPaths())
}

// answerFlags collects the repeated --answer FIELD=VALUE.
type answerFlags map[string]string

func (a answerFlags) String() string { return "" }

func (a answerFlags) Set(s string) error {
	field, value, ok := strings.Cut(s, "=")
	if !ok || field == "" {
		return errors.New("want FIELD=VALUE")
	}
	if _, ok := a[field]; ok {
		return fmt.Errorf("field %q is answered twice", field)
	}
	a[field] = value
	return nil
}

func printPlan(w io.Writer, p *desk.Plan) {
	fmt.Fprintf(w, "type: %s (%s)\n", p.Type.Key, p.Type.Kind)
	if p.Amount != nil {
		fmt.Fprintf(w, "amount: %d.%02d %s\n", *p.Amount/100, *p.Amount%100, p.Currency)
	}
	if len(p.Approvals) == 0 {
		fmt.Fprintln(w, "approvals: none")
	} else {
		fmt.Fprintln(w, "approvals:")
	}
	for _, a := range p.Approvals {
		switch {
		case a.Holder == "":
			fmt.Fprintf(w, "  stage %d, %s: blocked, nobody may decide\n", a.Stage, a.Group)
		case a.Holder != a.Group:
			fmt.Fprintf(w, "  stage %d, %s: fallback %s: %s\n", a.Stage, a.Group, a.Holder, strings.Join(a.Deciders, ", "))
		default:
			fmt.Fprintf(w, "  stage %d, %s: %s\n", a.Stage, a.Group, strings.Join(a.Deciders, ", "))
		}
	}
	if p.Type.Routing != nil {
		fmt.Fprintf(w, "handled by: %s\n", p.Type.Routing.Group)
	}
	if len(p.Tasks) > 0 {
		fmt.Fprintln(w, "tasks:")
	}
	for _, t := range p.Tasks {
		if t.Provider != "" {
			fmt.Fprintf(w, "  %s: %s, sent to %s (%s)\n", t.Key, t.Group, t.Provider, t.Send)
			continue
		}
		fmt.Fprintf(w, "  %s: %s\n", t.Key, t.Group)
	}
}

// lockDesk writes desk.lock beside the definitions, or verifies it.
func lockDesk(b *desk.Bundle, path string, verify bool, stdout io.Writer) error {
	st, err := os.Stat(path) //nolint:gosec // the operator names the definitions on their own machine
	if err != nil {
		return err
	}
	dir := path
	if !st.IsDir() {
		dir = filepath.Dir(path)
	}
	file := filepath.Join(dir, desk.LockFile)
	current := b.Lock()
	raw, err := os.ReadFile(file) //nolint:gosec // beside the definitions the operator names
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if verify {
			return fmt.Errorf("%s is missing: run trica desk lock", file)
		}
	case err != nil:
		return err
	default:
		locked, err := desk.ReadLock(raw)
		if err != nil {
			return err
		}
		if verify {
			err = current.Matches(locked)
		} else {
			err = current.Follows(locked)
		}
		if err != nil {
			return err
		}
	}
	if verify {
		fmt.Fprintf(stdout, "ok: %s, revision %d\n", file, current.Revision)
		return nil
	}
	out, err := current.Encode()
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, out, 0o644); err != nil { //nolint:gosec // a committed file, not a secret
		return err
	}
	fmt.Fprintf(stdout, "written: %s, revision %d\n", file, current.Revision)
	return nil
}
