package backup_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/backup"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

// A managed database is one an operator created for trica: the role trica
// connects as owns it but is no superuser, and it was born from a template
// that already holds schemas, extensions and grants of the operator's.

// TestManagedRestore imitates such a template on the ordinary test server.
func TestManagedRestore(t *testing.T) {
	needTools(t)
	base := os.Getenv("TRICA_TEST_DATABASE_URL")
	if base == "" {
		testdb.NewURL(t) // skips, or fails under TRICA_REQUIRE_DB=1
	}
	managedRestore(t, base, []string{
		`CREATE SCHEMA metric_helpers`,
		`CREATE FUNCTION metric_helpers.one() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
		`CREATE SCHEMA user_management`,
		`CREATE TABLE user_management.notes (n int)`,
	})
}

// TestSpiloRestore runs the same proof on the real thing: the Spilo image of
// the Zalando operator, whose template needs no imitation. It needs a Spilo
// server at TRICA_TEST_SPILO_URL (superuser, maintenance database); CI
// starts one and sets TRICA_REQUIRE_SPILO=1. See docs/CONTRIBUTING.md.
func TestSpiloRestore(t *testing.T) {
	base := os.Getenv("TRICA_TEST_SPILO_URL")
	if base == "" {
		if os.Getenv("TRICA_REQUIRE_SPILO") == "1" {
			t.Fatal("TRICA_REQUIRE_SPILO=1 but TRICA_TEST_SPILO_URL is not set")
		}
		t.Skip("TRICA_TEST_SPILO_URL not set: no Spilo server to restore into")
	}
	needTools(t)
	managedRestore(t, base, nil)
}

func exec1(t *testing.T, dbURL, sql string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func column(t *testing.T, dbURL, sql string) []string {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	rows, err := c.Query(ctx, sql)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const (
	foreignSchemas = `SELECT nspname::text FROM pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('public', 'information_schema') ORDER BY 1`
	extensions     = `SELECT extname || ' ' || pg_get_userbyid(extowner) FROM pg_extension ORDER BY 1`
)

func pgRestore() string {
	if name := os.Getenv("TRICA_PG_RESTORE"); name != "" {
		return name
	}
	return "pg_restore"
}

// managedRestore backs up and restores as a role without superuser rights,
// between databases that superuser creates on adminURL and prepares with
// template.
func managedRestore(t *testing.T, adminURL string, template []string) {
	t.Helper()
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	role := "trica_owner_" + hex.EncodeToString(b)
	exec1(t, adminURL, "CREATE ROLE "+role+" LOGIN PASSWORD 'owner-pw'")
	t.Cleanup(func() { exec1(t, adminURL, "DROP ROLE "+role) })

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	// newDB returns a database as the operator hands it over: URL for the
	// owner role and URL for the superuser.
	newDB := func() (owner, super string) {
		t.Helper()
		n++
		name := fmt.Sprintf("%s_%d", role, n)
		exec1(t, adminURL, "CREATE DATABASE "+name+" OWNER "+role)
		// Registered after the role's cleanup, so it runs before it.
		t.Cleanup(func() { exec1(t, adminURL, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
		su, ou := *u, *u
		su.Path, ou.Path = "/"+name, "/"+name
		ou.User = url.UserPassword(role, "owner-pw")
		for _, q := range template {
			exec1(t, su.String(), q)
		}
		return ou.String(), su.String()
	}

	src, srcSuper := newDB()
	if got := column(t, src, "SELECT current_setting('is_superuser')"); got[0] != "off" {
		t.Fatalf("the restoring role must not be a superuser: is_superuser = %s", got[0])
	}
	if got := column(t, src, foreignSchemas); !slices.Contains(got, "metric_helpers") || !slices.Contains(got, "user_management") {
		t.Fatalf("the database has no operator template: schemas %v", got)
	}
	s, err := store.Open(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate as a plain owner: %v", err)
	}
	// Enough to have history in every table; the volume proof is
	// TestBackupDropRestore.
	loadInventory(t, s, 2)
	s.Close()
	want := fingerprint(t, src)

	file := filepath.Join(t.TempDir(), "trica.dump")
	if _, err := backup.Backup(ctx, src, file, backup.Tools{}, quiet); err != nil {
		t.Fatal(err)
	}
	// The archive holds nothing of the operator's.
	list, err := exec.CommandContext(ctx, pgRestore(), "--list", file).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []string{"metric_helpers", "user_management", "pg_stat", "set_user"} {
		if strings.Contains(string(list), foreign) {
			t.Fatalf("the archive carries the operator's %q:\n%s", foreign, list)
		}
	}
	// An archive of the whole database, as releases before this one wrote it.
	whole := filepath.Join(t.TempDir(), "whole.dump")
	dump := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-owner", "--no-privileges", "--file="+whole, "--dbname="+srcSuper)
	if name := os.Getenv("TRICA_PG_DUMP"); name != "" {
		dump.Path = name
	}
	if out, err := dump.CombinedOutput(); err != nil {
		t.Fatalf("whole-database dump: %v: %s", err, out)
	}

	check := func(t *testing.T, dbURL, archive string, replace bool) {
		t.Helper()
		schemas, exts := column(t, dbURL, foreignSchemas), column(t, dbURL, extensions)
		if _, err := backup.Restore(ctx, dbURL, archive, backup.RestoreOptions{Replace: replace}, quiet); err != nil {
			t.Fatalf("restore (replace %v): %v", replace, err)
		}
		if got := fingerprint(t, dbURL); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("restore differs: %v, want %v", got, want)
		}
		if got := column(t, dbURL, foreignSchemas); !slices.Equal(got, schemas) {
			t.Fatalf("the operator's schemas changed: %v, were %v", got, schemas)
		}
		after := column(t, dbURL, extensions)
		for _, e := range exts {
			if !slices.Contains(after, e) {
				t.Fatalf("extension %q of the target is gone: %v", e, after)
			}
		}
	}

	for _, a := range []struct{ name, file string }{{"backup", file}, {"whole database archive", whole}} {
		t.Run(a.name, func(t *testing.T) {
			target, _ := newDB()
			check(t, target, a.file, false)
			check(t, target, a.file, true)
		})
	}
	t.Run("replace into an empty database", func(t *testing.T) {
		target, _ := newDB()
		check(t, target, file, true)
	})
	t.Run("extensions another role owns", func(t *testing.T) {
		target, super := newDB()
		exec1(t, super, "CREATE EXTENSION IF NOT EXISTS pg_trgm")
		exec1(t, super, "CREATE EXTENSION IF NOT EXISTS btree_gist")
		check(t, target, file, false)
		check(t, target, file, true)
	})
}

// The backup and the restore list are limited to the public schema and two
// extensions: a migration that creates anything elsewhere would be lost.
func TestMigrationsStayInWhatBackupCovers(t *testing.T) {
	s := testdb.New(t)
	dbURL := s.Pool.Config().ConnString()
	if got := column(t, dbURL, foreignSchemas); len(got) != 0 {
		t.Errorf("schemas outside public after migrating: %v", got)
	}
	got := column(t, dbURL, `SELECT extname::text FROM pg_extension WHERE extname <> 'plpgsql' ORDER BY 1`)
	if want := []string{"btree_gist", "pg_trgm"}; !slices.Equal(got, want) {
		t.Errorf("extensions after migrating %v, backup covers %v", got, want)
	}
}
