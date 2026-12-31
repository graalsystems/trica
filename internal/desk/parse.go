package desk

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxBytes bounds the size of a definitions directory.
const MaxBytes = 4 << 20

// Parse reads one definitions file. Unknown keys, anchors and aliases are refused, as is a
// key or value this version does not serve. Parse does not check what the definitions say:
// names that point nowhere or an approval nobody can give pass.
func Parse(data []byte) (*File, error) {
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty document")
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one YAML document: one per file")
	}
	// An alias would let a key hide from the version check under another path.
	if n := findAlias(&root); n != nil {
		return nil, fmt.Errorf("line %d: anchors and aliases are not allowed", n.Line)
	}

	var head struct {
		Format  string `yaml:"format"`
		Version int    `yaml:"version"`
	}
	if err := root.Decode(&head); err != nil {
		return nil, err
	}
	if head.Format != Format {
		return nil, fmt.Errorf("format is %q, want %q", head.Format, Format)
	}
	if head.Version != Version {
		return nil, fmt.Errorf("version is %d, want %d", head.Version, Version)
	}

	if err := checkGeneral(&root); err != nil {
		return nil, err
	}

	var f File
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	if err := strict.Decode(&f); err != nil {
		return nil, err
	}
	if err := checkSupport(&root); err != nil {
		return nil, err
	}
	return &f, nil
}

// checkGeneral refuses a types[].general that is not a boolean, with the key in the message
// (the decoder alone would only name the value).
func checkGeneral(root *yaml.Node) error {
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	var errs []error
	top := root.Content[0].Content
	for i := 0; i+1 < len(top); i += 2 {
		if top[i].Value != "types" || top[i+1].Kind != yaml.SequenceNode {
			continue
		}
		for _, t := range top[i+1].Content {
			if t.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(t.Content); j += 2 {
				if v := t.Content[j+1]; t.Content[j].Value == "general" && (v.Kind != yaml.ScalarNode || v.Tag != "!!bool") {
					errs = append(errs, fmt.Errorf("line %d: types[].general: %q is not a boolean (true or false)", v.Line, v.Value))
				}
			}
		}
	}
	return errors.Join(errs...)
}

func findAlias(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return n
	}
	for _, c := range n.Content {
		if a := findAlias(c); a != nil {
			return a
		}
	}
	return nil
}

// ReadPath reads a definitions file, or a directory of them, into one bundle, and returns
// the names of the files read.
func ReadPath(path string) (*Bundle, []string, error) {
	sources, err := ReadSources(path)
	if err != nil {
		return nil, nil, err
	}
	return FromSources(sources)
}

// ReadSources reads a definitions file, or the files of a directory, by name. In a
// directory every *.yaml and *.yml file is read; hidden entries (the ..data of a mounted
// ConfigMap) are not.
func ReadSources(path string) (map[string][]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	files := []string{path}
	if st.IsDir() {
		dir := path
		// A mounted ConfigMap is updated by swapping the link ..data. Resolving it
		// once reads all the files from the same version.
		if target, err := filepath.EvalSymlinks(filepath.Join(path, "..data")); err == nil {
			dir = target
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		files = nil
		for _, e := range entries {
			n := e.Name()
			if ext := filepath.Ext(n); strings.HasPrefix(n, ".") || (ext != ".yaml" && ext != ".yml") {
				continue
			}
			full := filepath.Join(dir, n)
			// Stat follows the links a mounted ConfigMap is made of.
			fi, err := os.Stat(full)
			if err != nil {
				return nil, err
			}
			if !fi.IsDir() {
				files = append(files, full)
			}
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("%s: no *.yaml or *.yml file", path)
		}
	}
	sources := map[string][]byte{}
	total := 0
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // the operator names the definitions directory
		if err != nil {
			return nil, err
		}
		if total += len(raw); total > MaxBytes {
			return nil, fmt.Errorf("%s: the definitions are larger than %d bytes", path, MaxBytes)
		}
		sources[filepath.Base(f)] = raw
	}
	return sources, nil
}

// FromSources parses definitions files, by name, into one bundle, and returns the names
// in the order they were read.
func FromSources(sources map[string][]byte) (*Bundle, []string, error) {
	var parsed []*File
	var names []string
	digests := map[string]string{}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		p, err := Parse(sources[name])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if err := digest(digests, sources[name]); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		parsed, names = append(parsed, p), append(names, name)
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	b, err := merge(parsed, names)
	if err != nil {
		return nil, nil, err
	}
	b.Digests = digests
	return b, names, nil
}

// merge puts the files together. A group, provider or catalog declared by two files would
// silently replace the other, so it is refused; so is a revision declared twice or never.
func merge(files []*File, names []string) (*Bundle, error) {
	b := &Bundle{Groups: map[string]Group{}, Providers: map[string]Provider{}, Catalogs: map[string][]Item{}}
	var errs []error
	revisionIn := ""
	for i, f := range files {
		if f.Revision != 0 {
			if revisionIn != "" {
				errs = append(errs, fmt.Errorf("%s: revision is already declared in %s", names[i], revisionIn))
			}
			revisionIn, b.Revision = names[i], f.Revision
		}
		errs = append(errs, add(b.Groups, f.Groups, names[i], "group")...)
		errs = append(errs, add(b.Providers, f.Providers, names[i], "provider")...)
		errs = append(errs, add(b.Catalogs, f.Catalogs, names[i], "catalog")...)
		b.Categories = append(b.Categories, f.Categories...)
		b.Types = append(b.Types, f.Types...)
	}
	if b.Revision <= 0 {
		errs = append(errs, errors.New("one file must declare a positive revision"))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return b, nil
}

func add[V any](into, from map[string]V, file, what string) []error {
	keys := make([]string, 0, len(from))
	for k := range from {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var errs []error
	for _, k := range keys {
		if _, ok := into[k]; ok {
			errs = append(errs, fmt.Errorf("%s: %s %q is already declared", file, what, k))
		}
		into[k] = from[k]
	}
	return errs
}
