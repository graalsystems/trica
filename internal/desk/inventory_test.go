package desk

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/testdb"
	"github.com/graalsystems/trica/pkg/sdk"
)

// Only inventory.go reads the inventory, and it only reads (ADR 0086). The patterns are SQL,
// not the bare words, which the desk's prose uses freely.
func TestOnlyInventoryGoReadsTheInventory(t *testing.T) {
	tables := `(objects|relations|claims|attr_history|rel_claims|changesets)`
	touches := regexp.MustCompile(`(?i)\b(from|join|into|update)\s+` + tables + `\b`)
	writes := regexp.MustCompile(`(?i)\b(insert\s+into|update\s+\w+\s+set|delete\s+from|truncate)\b`)
	seen := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		seen++
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		switch path {
		case "inventory.go":
			if m := writes.Find(raw); m != nil {
				t.Errorf("inventory.go writes: %q", m)
			}
			if !touches.Match(raw) {
				t.Error("inventory.go reads no table: the guard looks at the wrong file")
			}
		case "inventory_test.go": // holds the patterns and reads the tables to count them
		default:
			if m := touches.Find(raw); m != nil {
				t.Errorf("%s reads the inventory: %q", path, m)
			}
		}
		return nil
	})
	if err != nil || seen < 20 {
		t.Fatalf("walked %d files: %v", seen, err)
	}
}

// fakeInventory serves devices by address and counts its reads.
type fakeInventory struct {
	devices map[string][]Device
	people  []Person
	reads   int
	err     error
}

func (f *fakeInventory) Devices(_ context.Context, _ Queryer, email string) ([]Device, error) {
	f.reads++
	return f.devices[normalise(email)], f.err
}

func (f *fakeInventory) Offered(_ context.Context, _ Queryer, email, id string) (*Device, error) {
	f.reads++
	for _, d := range f.devices[normalise(email)] {
		if d.ID == id {
			return &d, f.err
		}
	}
	return nil, f.err
}

func (f *fakeInventory) People(context.Context, Queryer, string) ([]Person, error) {
	f.reads++
	return f.people, f.err
}

const (
	laptopA = "0f8fad5b-d9cb-469f-a165-70867728950e"
	laptopB = "1f8fad5b-d9cb-469f-a165-70867728950e"
)

func TestResolveDevices(t *testing.T) {
	mine := Device{ID: laptopA, Name: "lap-a", Model: "Laptop 14", OS: "Windows 11", Serial: "S1"}
	inv := &fakeInventory{devices: map[string][]Device{
		"alice@example.org": {mine},
		"bob@example.org":   {{ID: laptopB, Name: "lap-b"}},
	}}
	e := &Engine{Inventory: inv}
	resolve := func(requester, id string) error {
		return e.resolveDevices(context.Background(), nil, &filled{
			form: map[string]any{"pc": map[string]any{"id": id}}, devices: map[string]string{"pc": id}}, requester)
	}
	want := "pc: " + noDevice
	for name, c := range map[string]struct{ requester, id string }{
		"a forged identifier":     {"alice@example.org", "2f8fad5b-d9cb-469f-a165-70867728950e"},
		"a malformed identifier":  {"alice@example.org", "not-a-uuid"},
		"an empty identifier":     {"alice@example.org", ""},
		"the device of another":   {"alice@example.org", laptopB},
		"a person of no device":   {"carol@example.org", laptopA},
		"a future colleague":      {"", laptopA},
		"the device, to somebody": {"bob@example.org", laptopA},
	} {
		t.Run(name, func(t *testing.T) {
			err := resolve(c.requester, c.id)
			var bad *InvalidForm
			if !errors.As(err, &bad) || len(bad.Errors) != 1 || bad.Errors[0].Field+": "+bad.Errors[0].Message != want {
				t.Fatalf("error %v, want invalid-form %q", err, want)
			}
		})
	}
	f := &filled{form: map[string]any{"pc": map[string]any{"id": laptopA}}, devices: map[string]string{"pc": laptopA}}
	if err := e.resolveDevices(context.Background(), nil, f, "alice@example.org"); err != nil {
		t.Fatal(err)
	}
	got := f.form["pc"].(map[string]any)
	if got["id"] != laptopA || got["name"] != "lap-a" || got["model"] != "Laptop 14" || got["os"] != "Windows 11" || got["serial"] != "S1" || len(got) != 5 {
		t.Fatalf("copy = %v", got)
	}
}

// A form without a device never reads the inventory, and a failure of the inventory is an
// error of its own, not a refusal of the answer.
func TestResolveDevicesReadsOnlyForDevices(t *testing.T) {
	inv := &fakeInventory{err: errors.New("down")}
	e := &Engine{Inventory: inv}
	plain := &filled{form: map[string]any{"pc": map[string]any{"text": "grey"}}, devices: map[string]string{}}
	if err := e.resolveDevices(context.Background(), nil, plain, "alice@example.org"); err != nil || inv.reads != 0 {
		t.Fatalf("text only: %v after %d reads", err, inv.reads)
	}
	f := &filled{form: map[string]any{}, devices: map[string]string{"pc": laptopA}}
	err := e.resolveDevices(context.Background(), nil, f, "alice@example.org")
	var bad *InvalidForm
	if err == nil || errors.As(err, &bad) {
		t.Fatalf("an outage gave %v", err)
	}
}

func TestLookupWho(t *testing.T) {
	b, hardware := soundBundle(t)
	outage := &b.Types[1]
	const buyer, plain = "ann@example.com", "zed@example.com"
	for name, c := range map[string]struct {
		t          *RequestType
		delegated  bool
		self, for_ string
		want       string
		refused    bool
	}{
		"myself, no parameter":      {hardware, false, plain, "", plain, false},
		"myself by my address":      {hardware, false, plain, plain, plain, false},
		"my address in other case":  {hardware, false, plain, "ZED@Example.COM", plain, false},
		"somebody, entitled":        {hardware, false, buyer, " Bob@Example.com ", "bob@example.com", false},
		"somebody, not entitled":    {hardware, false, plain, "bob@example.com", "", true},
		"somebody, type without it": {outage, false, buyer, "bob@example.com", "", true},
		"somebody, unknown type":    {nil, false, buyer, "bob@example.com", "", true},
		"somebody, delegated":       {hardware, true, buyer, "bob@example.com", "", true},
		"myself, delegated":         {hardware, true, plain, "", plain, false},
		"no address in the session": {hardware, false, "", "bob@example.com", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := lookupWho(b, c.t, c.delegated, c.self, c.for_)
			if (err != nil) != c.refused || got != c.want || (err != nil && !errors.Is(err, ErrNotAllowed)) {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
	// The refusal is one text, whatever was asked.
	_, a := lookupWho(b, hardware, false, "zed@example.com", "bob@example.com")
	_, z := lookupWho(b, nil, false, "zed@example.com", "nobody@example.com")
	if a.Error() != z.Error() {
		t.Fatalf("refusals differ: %q, %q", a, z)
	}
}

// What is handed to a provider of an object answer: the four values or the words, never the
// identifier, and nothing when the field does not share.
func TestObjectAnswerInTheHandoff(t *testing.T) {
	b, typ := soundBundle(t)
	form := func(v map[string]any) map[string]any { return map[string]any{"pc": v} }
	device := form(map[string]any{"id": laptopA, "name": "lap-a", "model": "Laptop 14", "os": "Windows 11", "serial": "S1"})
	if got := b.shared(typ, device); len(got) != 0 {
		t.Fatalf("a field that does not share shared %v", got)
	}
	typ.Fields[4].ShareWithProvider = true
	got := b.shared(typ, device)
	if len(got) != 1 || got[0].Value != "lap-a, Laptop 14, Windows 11, S1" || strings.Contains(got[0].Value, laptopA) {
		t.Fatalf("device: %v", got)
	}
	if got := b.shared(typ, form(map[string]any{"text": "the grey one"})); len(got) != 1 || got[0].Value != "the grey one" {
		t.Fatalf("words: %v", got)
	}
	if got := b.shared(typ, form(map[string]any{"id": laptopA, "name": "n", "os": ""})); strings.Contains(got[0].Value, laptopA) || got[0].Value != "n" {
		t.Fatalf("empty values: %v", got)
	}
}

// --- the database ---

// seed fills an inventory through the reconcile engine, never by hand: Alice has two laptops
// a third that goes absent and a fourth whose relation is closed; Bob has one; a person
// and a device are there to be mistaken for each other.
func seed(t *testing.T) (*Engine, map[string]string) {
	t.Helper()
	s := testdb.New(t)
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	reg := schema.Builtin()
	re := &reconcile.Engine{Store: s, Schema: func() *schema.Registry { return reg }, Policy: reconcile.Policy{AbsentAfter: 30 * time.Minute}, Now: func() time.Time { return now }}
	ctx := context.Background()
	batch := func(gone, closed bool) *sdk.Batch {
		b := sdk.NewBatch("intune:test", sdk.ScopeFull)
		b.ObservedAt = now
		b.Object("alice", "person").Identify("email", "alice@example.org").Set("name", "Alice Martin")
		b.Object("bob", "person").Identify("email", "bob@example.org").Set("name", "Bob Durand")
		dev := func(ref, serial, model string) *sdk.Object {
			return b.Object(ref, "device").Identify("serial", serial).Identify("name", ref).Set("model", model).Set("os_name", "Windows").Set("os_version", "11")
		}
		dev("lap-a1", "SA1", "Laptop 14")
		dev("lap-a2", "SA2", "Laptop 16")
		dev("lap-b1", "SB1", "Laptop 14")
		dev("lap-old", "SOLD", "Laptop 13")
		b.Relate("used_by", "lap-a1", "alice")
		b.Relate("used_by", "lap-a2", "alice")
		b.Relate("used_by", "lap-b1", "bob")
		if !closed {
			b.Relate("used_by", "lap-old", "alice")
		}
		if !gone {
			dev("lap-gone", "SGONE", "Laptop 12")
			b.Relate("used_by", "lap-gone", "alice")
		}
		return b
	}
	apply := func(b *sdk.Batch) {
		t.Helper()
		if _, err := re.Apply(ctx, b, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	apply(batch(false, false))
	now = now.Add(20 * time.Minute)
	apply(batch(true, true))
	now = now.Add(20 * time.Minute)
	if _, err := re.SweepAbsent(ctx); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	rows, err := s.Pool.Query(ctx, `SELECT coalesce(attrs->>'name', display), id::text FROM objects`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	return &Engine{Store: &Store{DB: s}}, ids
}

func names(ds []Device) []string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.Name)
	}
	return out
}

func TestInventoryDevices(t *testing.T) {
	e, ids := seed(t)
	ctx := context.Background()
	q := e.Store.DB.Pool
	inv := sqlInventory{}
	for _, want := range []string{"lap-a1", "lap-a2", "lap-b1", "lap-old", "lap-gone", "Alice Martin"} {
		if ids[want] == "" {
			t.Fatalf("no object %q in %v", want, ids)
		}
	}
	count := func() map[string]int {
		out := map[string]int{}
		for _, tbl := range []string{"objects", "claims", "attr_history", "relations", "rel_claims", "changesets"} {
			var n int
			if err := q.QueryRow(ctx, `SELECT count(*) FROM `+tbl).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out[tbl] = n
		}
		return out
	}
	before := count()

	got, err := inv.Devices(ctx, q, "alice@example.org")
	if err != nil || !slices.Equal(names(got), []string{"lap-a1", "lap-a2"}) {
		t.Fatalf("alice: %v, %v", got, err)
	}
	if d := got[0]; d.ID != ids["lap-a1"] || d.Model != "Laptop 14" || d.OS != "Windows 11" || d.Serial != "SA1" {
		t.Fatalf("four values: %+v", d)
	}
	if mixed, _ := inv.Devices(ctx, q, " Alice@Example.ORG "); !slices.Equal(names(mixed), []string{"lap-a1", "lap-a2"}) {
		t.Fatalf("the case of the address matters: %v", mixed)
	}
	if bob, _ := inv.Devices(ctx, q, "bob@example.org"); !slices.Equal(names(bob), []string{"lap-b1"}) {
		t.Fatalf("bob: %v", bob)
	}
	for _, nobody := range []string{"carol@example.org", "", "%", "alice@example.or"} {
		if got, err := inv.Devices(ctx, q, nobody); err != nil || len(got) != 0 {
			t.Fatalf("%q: %v, %v", nobody, got, err)
		}
	}

	offered := func(email, id string) bool {
		d, err := inv.Offered(ctx, q, email, id)
		if err != nil {
			t.Fatal(err)
		}
		return d != nil
	}
	for name, c := range map[string]struct {
		email, id string
		want      bool
	}{
		"her device":             {"alice@example.org", ids["lap-a1"], true},
		"in capitals":            {"ALICE@example.org", strings.ToUpper(ids["lap-a2"]), true},
		"the device of bob":      {"alice@example.org", ids["lap-b1"], false},
		"an absent device":       {"alice@example.org", ids["lap-gone"], false},
		"a closed relation":      {"alice@example.org", ids["lap-old"], false},
		"a person, not a device": {"alice@example.org", ids["Alice Martin"], false},
		"a malformed identifier": {"alice@example.org", "x'; DROP TABLE objects;--", false},
		"nobody":                 {"", ids["lap-a1"], false},
	} {
		if got := offered(c.email, c.id); got != c.want {
			t.Errorf("%s: offered %v, want %v", name, got, c.want)
		}
	}

	people, err := inv.People(ctx, q, "ALI")
	if err != nil || len(people) != 1 || people[0] != (Person{Name: "Alice Martin", Email: "alice@example.org"}) {
		t.Fatalf("people: %v, %v", people, err)
	}
	if byMail, _ := inv.People(ctx, q, "example.org"); len(byMail) != 2 || byMail[0].Name != "Alice Martin" {
		t.Fatalf("by address: %v", byMail)
	}
	for _, q2 := range []string{"al", "", "  a ", "%%%", "_li"} {
		if got, _ := inv.People(ctx, q, q2); len(got) != 0 {
			t.Errorf("%q found %v", q2, got)
		}
	}
	after := count()
	for tbl, n := range before {
		if after[tbl] != n {
			t.Errorf("%s: %d rows before reading, %d after", tbl, n, after[tbl])
		}
	}
}
