package desk_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

const examples = "../../docs/examples/desk"

// definitions copies the example definitions, then applies edits: {file, old, new}.
func definitions(t *testing.T, edits ...[3]string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		raw, err := os.ReadFile(filepath.Join(examples, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, e := range edits {
			if e[0] != name {
				continue
			}
			if !strings.Contains(text, e[1]) {
				t.Fatalf("%s does not hold %q", name, e[1])
			}
			text = strings.Replace(text, e[1], e[2], 1)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func revision(n string) [3]string { return [3]string{"groups.yaml", "revision: 1", "revision: " + n} }

var replaceBuyer = [3]string{"groups.yaml", "members: [buyer.one@example.com, buyer.two@example.com]",
	"members: [Buyer.Three@example.com, buyer.two@example.com]"}

func newLoader(s *store.Store, dir string) *desk.Loader {
	return &desk.Loader{Store: &desk.Store{DB: s}, Dir: dir, Audit: &audit.Log{Store: s}}
}

// state is everything an activation writes.
func state(t *testing.T, s *store.Store) string {
	t.Helper()
	var out string
	if err := s.Pool.QueryRow(context.Background(), `SELECT concat_ws(' | ',
		(SELECT string_agg(revision || ' ' || digest, ',' ORDER BY revision) FROM desk_definitions),
		(SELECT string_agg(group_name || '/' || kind || '/' || member, ',' ORDER BY group_name, member) FROM desk_group_members),
		(SELECT count(*) FROM audit_log))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLoadActivates(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	d := &desk.Store{DB: s}
	if _, err := d.Active(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("before any activation: %v", err)
	}

	a, err := newLoader(s, definitions(t)).Load(ctx, "system:test")
	if err != nil {
		t.Fatal(err)
	}
	if a.Revision != 1 || a.PreviousRevision != 0 || len(a.Groups) != 6 {
		t.Fatalf("first activation: %+v", a)
	}
	got, err := d.Active(ctx)
	if err != nil || got.Revision != 1 || got.Digest != a.Digest || len(got.Bundle.Types) == 0 || len(got.Bundle.Groups) != 6 {
		t.Fatalf("in force: %+v, %v", got, err)
	}
	var members int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM desk_group_members WHERE group_name = 'purchasing' AND kind = 'person'`).Scan(&members); err != nil || members != 2 {
		t.Fatal(members, err)
	}

	var actor, action, target, details string
	if err := s.Pool.QueryRow(ctx, `SELECT actor, action, target, details::text FROM audit_log`).Scan(&actor, &action, &target, &details); err != nil {
		t.Fatal(err)
	}
	if actor != "system:test" || action != "desk.definitions.activate" || target != "desk/definitions/1" ||
		!strings.Contains(details, a.Digest) || !strings.Contains(details, `"purchasing"`) || strings.Contains(details, "@") {
		t.Errorf("audit entry: %s %s %s %s", actor, action, target, details)
	}

	// The same content again, comments aside, changes nothing and is no refusal.
	before := state(t, s)
	same := definitions(t, [3]string{"groups.yaml", "format: trica-desk", "# a comment\nformat: trica-desk"})
	if a, err := newLoader(s, same).Load(ctx, "system:test"); err != nil || a != nil {
		t.Fatal(a, err)
	}
	if after := state(t, s); after != before {
		t.Errorf("changed:\n%s\n%s", before, after)
	}

	// A higher revision names only the groups whose members changed.
	a, err = newLoader(s, definitions(t, revision("3"), replaceBuyer)).Load(ctx, "user:abc")
	if err != nil {
		t.Fatal(err)
	}
	if a.Revision != 3 || a.PreviousRevision != 1 || len(a.Groups) != 1 || a.Groups[0].Name != "purchasing" ||
		!slices.Equal(a.Groups[0].Before.People, []string{"buyer.one@example.com", "buyer.two@example.com"}) ||
		!slices.Equal(a.Groups[0].After.People, []string{"buyer.three@example.com", "buyer.two@example.com"}) {
		t.Fatalf("second activation: %+v", a)
	}
	got, err = d.Active(ctx)
	if err != nil || got.Revision != 3 {
		t.Fatal(got, err)
	}
}

func TestLoadRefuses(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	if _, err := newLoader(s, definitions(t, revision("2"))).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	before := state(t, s)
	for name, tc := range map[string]struct {
		dir, reason string
	}{
		"a lower revision":            {definitions(t, replaceBuyer), desk.RefusedStale},
		"the revision in force":       {definitions(t, revision("2"), replaceBuyer), desk.RefusedConflict},
		"a group that does not exist": {definitions(t, revision("3"), [3]string{"types.yaml", "group: purchasing-under-500", "group: nobody"}), desk.RefusedInvalid},
		"a key of a later version":    {definitions(t, revision("3"), [3]string{"types.yaml", "    watchers:", "    retention: {keep_days: 30}\n    watchers:"}), desk.RefusedInvalid},
		"no directory":                {filepath.Join(t.TempDir(), "none"), desk.RefusedInvalid},
		"an empty directory":          {t.TempDir(), desk.RefusedInvalid},
	} {
		a, err := newLoader(s, tc.dir).Load(ctx, "system:test")
		var refused *desk.Refusal
		if a != nil || !errors.As(err, &refused) || refused.Reason != tc.reason {
			t.Errorf("%s: %+v, %v; want a refusal %q", name, a, err, tc.reason)
		}
		if after := state(t, s); after != before {
			t.Errorf("%s changed something:\n%s\n%s", name, before, after)
		}
	}
}

type brokenAudit struct{}

func (brokenAudit) AppendTx(context.Context, pgx.Tx, audit.Entry) (*audit.Entry, error) {
	return nil, errors.New("no audit")
}

// Neither the hook (the messages of a later story) nor the audit entry is optional: when
// one fails, nothing is activated.
func TestLoadIsAllOrNothing(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	if _, err := newLoader(s, definitions(t)).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	before := state(t, s)
	next := definitions(t, revision("2"), replaceBuyer)

	hooked := newLoader(s, next)
	var seen []desk.Activation
	hooked.OnActivate = func(_ context.Context, _ *desk.Tx, a desk.Activation) error {
		seen = append(seen, a)
		return errors.New("no queue")
	}
	unaudited := newLoader(s, next)
	unaudited.Audit = brokenAudit{}
	for name, l := range map[string]*desk.Loader{"the hook": hooked, "the audit": unaudited} {
		a, err := l.Load(ctx, "system:test")
		var refused *desk.Refusal
		if a != nil || err == nil || errors.As(err, &refused) {
			t.Errorf("%s: %+v, %v", name, a, err)
		}
		if after := state(t, s); after != before {
			t.Errorf("%s: something was written:\n%s\n%s", name, before, after)
		}
	}
	if len(seen) != 1 || seen[0].Revision != 2 || len(seen[0].Groups) != 1 {
		t.Errorf("the hook saw %+v", seen)
	}
}

func TestLoadTakesTurns(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	dir := definitions(t)

	t.Run("replicas starting together activate once", func(t *testing.T) {
		var wg sync.WaitGroup
		activated := make(chan bool, 4)
		for range 4 {
			wg.Go(func() {
				a, err := newLoader(s, dir).Load(ctx, "system:test")
				if err != nil {
					t.Error(err)
				}
				activated <- a != nil
			})
		}
		wg.Wait()
		n := 0
		for range 4 {
			if <-activated {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d activations", n)
		}
	})

	// 7426207 orders activations between them, 7426206 orders them with desk writes.
	for _, lock := range []int{7426207, 7426206} {
		conn, err := s.Pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, lock); err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		if _, err := newLoader(s, definitions(t, revision("2"))).Load(short, "system:test"); err == nil {
			t.Errorf("activated while lock %d was held", lock)
		}
		cancel()
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, lock); err != nil {
			t.Fatal(err)
		}
		conn.Release()
	}
}

// A mounted ConfigMap is a set of links through ..data, which an update swaps: all the
// files must come from one version of it.
func TestReadSourcesFollowsOneVersionOfAConfigMap(t *testing.T) {
	dir := t.TempDir()
	version := filepath.Join(dir, "..v1")
	for _, err := range []error{
		os.Mkdir(version, 0o700),
		os.WriteFile(filepath.Join(version, "a.yaml"), []byte("one"), 0o600),
		os.Symlink("..v1", filepath.Join(dir, "..data")),
		os.Symlink("..data/a.yaml", filepath.Join(dir, "a.yaml")),
		// A file added by the next version, whose link appears before ..data moves.
		os.Symlink("..data/b.yaml", filepath.Join(dir, "b.yaml")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := desk.ReadSources(dir)
	if err != nil || len(got) != 1 || string(got["a.yaml"]) != "one" {
		t.Fatal(got, err)
	}
}
