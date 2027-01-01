// Command trica is the trica server and its administration commands.
//
//	trica server  [--config FILE]   serve the inventory
//	trica migrate [--config FILE] up|down|status   (down rolls back one step)
//	trica collector --config FILE   run collectors remotely, sending over mTLS
//	trica collector check --targets FILE   check a targets file, contacting nothing
//	trica collector reset-identity --config FILE --target KIND:NAME
//	trica export  write the inventory as JSON or YAML
//	trica import  submit a JSON or YAML file to the reconciliation engine
//	trica backup  [--config FILE] (--file F | --dir D)
//	trica restore [--config FILE] --file F [--replace]
//	trica token   [--config FILE] create|list|revoke   (API tokens)
//	trica enrol   [--config FILE] create|list|revoke|ca (enrolment tokens, certificates, CA certificate)
//	trica source  [--config FILE] retire KIND:NAME (a source that is gone for good)
//	trica desk    check|plan|lock DIR | paths --json   (service desk)
//	trica mcp     tools --json   (the desk's MCP tool definitions)
//	trica version
//
// Logic lives in internal packages; this package only wires flags.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/graalsystems/trica/internal/backup"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/store"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	os.Exit(mainCode())
}

func mainCode() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "trica:", err)
		}
		return 1
	}
	return 0
}

const usage = `usage: trica <command> [flags]

commands:
  server   serve the inventory (HTTP, background loops)
  migrate  apply pending migrations (up), roll the latest one back (down)
           or print the schema version (status)
  collector run collectors at a site the server cannot reach (--config FILE),
           check a targets file (collector check --targets FILE): every
           target is built as at start, nothing is contacted; or make one
           target enrol again (collector reset-identity --target KIND:NAME)
  export   write the inventory (objects, attributes, relations) as JSON or YAML
  import   submit a JSON or YAML file to the reconciliation engine
  backup   write a consistent archive of the database (--file F, or --dir D
           for a timestamped name); needs pg_dump 18
  restore  load an archive into an empty database (--file F), or over an
           existing one (--replace, server stopped); runs migrations up
  token    create (prints the token once on stdout), list or revoke API tokens
  enrol    create an enrolment token for an agent or collector (prints it once
           on stdout; --prefix for a class token shared by a fleet), list the
           certificates issued, revoke a token or certificates, or print the
           transport CA's public certificate (ca)
  source   retire a source that is gone for good, so it stops being stale
  theme    check a UI theme (theme check ARCHIVE.zip|DIR): the checks the server runs
  catalog  check an application catalog (catalog check FILE|DIR): the checks a
           catalog target runs before declaring anything
  desk     check the service desk definitions (desk check DIR), show who would
           approve a request (desk plan), write or verify desk.lock (desk lock),
           print the paths of the portal listener (desk paths --json)
  mcp      print the definitions of the desk's MCP tools (mcp tools --json)
  glpi-mock serve a test double of the legacy REST API of GLPI, to try the
           hand-off to a provider without one (glpi-mock serve), or print the
           certificate it presents (glpi-mock cert)
  version  print the version

server, migrate, backup, restore, token, enrol and source read the database URL from TRICA_DATABASE_URL or the file
named by database.url_file in the configuration; export and import from
--database-url or TRICA_DATABASE_URL.`

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return errors.New("no command")
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "export":
		return runExport(ctx, args, stdout, stderr, getenv)
	case "import":
		return runImport(ctx, args, stdin, stdout, stderr, getenv)
	case "theme":
		return runTheme(args, stdout, stderr)
	case "catalog":
		return runCatalog(args, stdout, stderr)
	case "desk":
		return runDesk(args, stdout, stderr)
	case "mcp":
		return runMCP(ctx, args, stdout, stderr)
	case "glpi-mock":
		return runGLPIMock(ctx, args, stdout, stderr)
	case "token":
		return runToken(ctx, args, stdout, stderr, getenv)
	case "enrol":
		return runEnrol(ctx, args, stdout, stderr, getenv)
	case "source":
		return runSource(ctx, args, stderr, getenv)
	case "collector":
		return runCollector(ctx, args, stdout, stderr, getenv)
	case "server", "migrate", "backup", "restore":
	case "help", "-h", "--help":
		fmt.Fprintln(stdout, usage)
		return nil
	default:
		fmt.Fprintln(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", getenv("TRICA_CONFIG"), "configuration file (YAML)")
	file := fs.String("file", "", "backup: archive to write; restore: archive to read")
	dir := fs.String("dir", "", "backup: directory for a timestamped archive name")
	replace := fs.Bool("replace", false, "restore: drop the target database's tables first")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := server.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	log := newLogger(stderr, cfg.LogLevel)

	switch cmd {
	case "migrate":
		return migrate(ctx, cfg, fs.Args(), stdout)
	case "backup":
		return runBackup(ctx, cfg, log, *file, *dir, stdout)
	case "restore":
		return runRestore(ctx, cfg, log, *file, *replace, stdout)
	}
	return server.New(cfg, log, version, components(cfg)...).Run(ctx)
}

func newLogger(w io.Writer, level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l}))
}

func migrate(ctx context.Context, cfg *server.Config, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("migrate: want up, down or status")
	}
	url, err := cfg.DatabaseURL()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer st.Close()
	switch args[0] {
	case "up":
		if err := st.Migrate(ctx); err != nil {
			return err
		}
	case "down":
		if err := st.MigrateDownOne(ctx); err != nil {
			return err
		}
	case "status":
	default:
		return fmt.Errorf("migrate: unknown action %q", args[0])
	}
	v, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "schema version %d\n", v)
	return nil
}

func runBackup(ctx context.Context, cfg *server.Config, log *slog.Logger, file, dir string, stdout io.Writer) error {
	if (file == "") == (dir == "") {
		return errors.New("backup: give exactly one of --file and --dir")
	}
	if file == "" {
		file = filepath.Join(dir, "trica-"+time.Now().UTC().Format("20060102T150405Z")+".dump")
	}
	url, err := cfg.DatabaseURL()
	if err != nil {
		return err
	}
	info, err := backup.Backup(ctx, url, file, backup.Tools{}, log)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "backup %s schema version %d, %d bytes, %.1fs\n", info.File, info.Version, info.Bytes, info.Duration.Seconds())
	return nil
}

func runRestore(ctx context.Context, cfg *server.Config, log *slog.Logger, file string, replace bool, stdout io.Writer) error {
	if file == "" {
		return errors.New("restore: --file is required")
	}
	url, err := cfg.DatabaseURL()
	if err != nil {
		return err
	}
	info, err := backup.Restore(ctx, url, file, backup.RestoreOptions{Replace: replace}, log)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "restored %s: archive schema version %d, now %d, %.1fs\n", info.File, info.Version, info.Migrated, info.Duration.Seconds())
	return nil
}
