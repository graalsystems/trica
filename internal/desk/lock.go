package desk

// The lock keeps a set of definitions honest: it records the revision and the
// fingerprint of every entry, so that a content that changes without the revision rising
// is caught in the change that makes it. A server only takes a higher revision.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LockFile is the name of the lock, beside the definitions.
const LockFile = "desk.lock"

const lockHeader = "# Written by `trica desk lock`: the revision and fingerprints of these definitions.\n"

// Lock is the content of desk.lock.
type Lock struct {
	Revision int               `yaml:"revision"`
	Entries  map[string]string `yaml:"entries"`
}

// Lock returns the lock of the bundle.
func (b *Bundle) Lock() Lock {
	return Lock{Revision: b.Revision, Entries: b.Digests}
}

// Encode writes a lock as desk.lock holds it.
func (l Lock) Encode() ([]byte, error) {
	var out bytes.Buffer
	out.WriteString(lockHeader)
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

// ReadLock reads a desk.lock.
func ReadLock(data []byte) (Lock, error) {
	var l Lock
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&l); err != nil && !errors.Is(err, io.EOF) {
		return l, fmt.Errorf("%s: %w", LockFile, err)
	}
	if l.Revision <= 0 {
		return l, fmt.Errorf("%s: no positive revision", LockFile)
	}
	return l, nil
}

// changed names the entries that differ between two locks.
func changed(a, b Lock) []string {
	var out []string
	all := maps.Clone(a.Entries)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, b.Entries)
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if a.Entries[k] != b.Entries[k] {
			out = append(out, k)
		}
	}
	return out
}

// Follows says whether the definitions may replace those the lock records: the revision
// never goes back, and rises with any change.
func (l Lock) Follows(locked Lock) error {
	switch c := changed(locked, l); {
	case l.Revision < locked.Revision:
		return fmt.Errorf("revision %d is lower than the locked revision %d", l.Revision, locked.Revision)
	case len(c) > 0 && l.Revision == locked.Revision:
		return fmt.Errorf("changed without raising the revision above %d: %s", locked.Revision, strings.Join(c, ", "))
	}
	return nil
}

// Matches says whether the lock records exactly these definitions.
func (l Lock) Matches(locked Lock) error {
	if err := l.Follows(locked); err != nil {
		return err
	}
	if l.Revision != locked.Revision || len(changed(locked, l)) > 0 {
		return fmt.Errorf("%s records revision %d, the definitions are at revision %d: run trica desk lock", LockFile, locked.Revision, l.Revision)
	}
	return nil
}

// digest adds to into the fingerprint of every entry of one file. It reads the values as
// written rather than the structures, so that a release that learns a key does not change
// the fingerprint of definitions that do not use it.
func digest(into map[string]string, data []byte) error {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	put := func(name string, v any) error {
		raw, err := json.Marshal(v) // keys come out sorted
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		sum := sha256.Sum256(raw)
		into[name] = "sha256:" + hex.EncodeToString(sum[:])
		return nil
	}
	for _, section := range []string{"groups", "providers", "catalogs"} {
		entries, _ := doc[section].(map[string]any)
		for name, v := range entries {
			if err := put(section+"/"+name, v); err != nil {
				return err
			}
		}
	}
	// The categories are a list whose order is the display order: one entry, so that a
	// reorder changes the lock as an edit does.
	if cats, ok := doc["categories"].([]any); ok {
		if err := put("categories", cats); err != nil {
			return err
		}
	}
	types, _ := doc["types"].([]any)
	for _, v := range types {
		t, _ := v.(map[string]any)
		if err := put(fmt.Sprintf("types/%v", t["key"]), v); err != nil {
			return err
		}
	}
	return nil
}
