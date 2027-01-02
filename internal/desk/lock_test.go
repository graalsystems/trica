package desk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The example lock is the lock of the example definitions.
func TestExampleLockIsCurrent(t *testing.T) {
	b, _, err := ReadPath("../../docs/examples/desk")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../docs/examples/desk/" + LockFile)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := ReadLock(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Lock().Matches(locked); err != nil {
		t.Fatal(err)
	}
}

func TestLock(t *testing.T) {
	read := func(doc string) Lock {
		t.Helper()
		path := filepath.Join(t.TempDir(), "a.yaml")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		b, _, err := ReadPath(path)
		if err != nil {
			t.Fatal(err)
		}
		return b.Lock()
	}
	raised := func(doc string) string { return strings.Replace(doc, "revision: 1", "revision: 2", 1) }
	locked := read(sound)

	// The order of the keys and the comments are not the content.
	same := read("# a comment\n" + strings.Replace(sound, "{key: note, kind: text, label: {en: Note}}", "{label: {en: Note}, kind: text, key: note}", 1))
	if err := same.Matches(locked); err != nil {
		t.Errorf("a rewrite: %v", err)
	}
	if err := read(raised(sound)).Follows(locked); err != nil {
		t.Errorf("a raised revision alone: %v", err)
	}
	for entry, change := range map[string][2]string{
		"groups/solo":      {"[erin@example.com]", "[erin@example.com, fay@example.com]"},
		"providers/it":     {"adapter: manual", "adapter: manual, ref_pattern: x"},
		"catalogs/devices": {"price_cents: 30000", "price_cents: 31000"},
		"types/outage":     {"title: {en: Outage}", "title: {en: Breakdown}"},
	} {
		doc := strings.Replace(sound, change[0], change[1], 1)
		err := read(doc).Follows(locked)
		if err == nil || !strings.HasSuffix(err.Error(), ": "+entry) {
			t.Errorf("%s changed: %v", entry, err)
		}
		next := read(raised(doc))
		if err := next.Follows(locked); err != nil {
			t.Errorf("%s with a raised revision: %v", entry, err)
		}
		if err := next.Matches(locked); err == nil || !strings.Contains(err.Error(), "run trica desk lock") {
			t.Errorf("%s with a stale lock: %v", entry, err)
		}
	}
	// A removed entry is a change too.
	before, _, _ := strings.Cut(sound, "  - key: outage")
	gone := read(before)
	if err := gone.Follows(locked); err == nil || !strings.HasSuffix(err.Error(), ": types/outage") {
		t.Errorf("a removed type: %v", err)
	}
	if err := locked.Follows(read(raised(sound))); err == nil || !strings.Contains(err.Error(), "lower") {
		t.Errorf("a revision going back: %v", err)
	}

	out, err := locked.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ReadLock(out)
	if err != nil || back.Matches(locked) != nil {
		t.Errorf("read back: %v %+v", err, back)
	}
	for _, bad := range []string{"", "revision: 0\n", "revision: 1\nother: 2\n", "["} {
		if _, err := ReadLock([]byte(bad)); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

// The categories are one ordered list in the lock: an edit and a reorder both change it.
func TestLockDigestsCategories(t *testing.T) {
	read := func(doc string) Lock {
		t.Helper()
		path := filepath.Join(t.TempDir(), "a.yaml")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		b, _, err := ReadPath(path)
		if err != nil {
			t.Fatal(err)
		}
		return b.Lock()
	}
	locked := read(withCategories())
	if locked.Entries["categories"] == "" {
		t.Fatalf("no categories entry: %v", locked.Entries)
	}
	if got := read(sound).Entries["categories"]; got != "" {
		t.Errorf("a file without categories has an entry: %q", got)
	}
	hw := "  - {key: hw, title: {en: Hardware}, description: {en: Devices}, icon: laptop}\n"
	help := "  - {key: help, title: {en: Help}, icon: question}\n"
	for name, doc := range map[string]string{
		"an edit":    strings.Replace(withCategories(), "icon: question", "icon: star", 1),
		"a reorder":  strings.Replace(withCategories(), hw+help, help+hw, 1),
		"a deletion": strings.Replace(withCategories(), help, "", 1),
	} {
		if doc == withCategories() {
			t.Fatalf("%s: nothing changed in the document", name)
		}
		err := read(doc).Follows(locked)
		if err == nil || !strings.HasSuffix(err.Error(), ": categories") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
