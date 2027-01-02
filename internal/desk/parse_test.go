package desk

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const header = "format: trica-desk\nversion: 1\n"

// typed wraps lines of one request type.
func typed(lines string) string {
	return header + "types:\n  - key: t\n" + lines
}

func TestExamplesParse(t *testing.T) {
	b, files, err := ReadPath("../../docs/examples/desk")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 || b.Revision != 1 || len(b.Types) != 4 || len(b.Groups) == 0 || len(b.Catalogs) == 0 || len(b.Providers) != 1 {
		t.Fatalf("files %v, bundle %+v", files, b)
	}
	hw := b.Types[0]
	if hw.Key != "standard-hardware" || hw.AmountFrom != "item" || len(hw.Approvals) != 2 || len(hw.Tasks) != 5 {
		t.Fatalf("standard-hardware = %+v", hw)
	}
	if a := hw.Approvals[0]; a.When.Op != OpLT || a.When.Field != "amount" || a.When.Number != 50000 ||
		!reflect.DeepEqual(a.Fallback, []string{"purchasing", "direction"}) {
		t.Errorf("first approval = %+v", a)
	}
	if got := hw.Fields[1].Options; len(got) != 3 || got[0].Key != "new-joiner" {
		t.Errorf("options = %+v", got)
	}
}

func TestParseConditions(t *testing.T) {
	for in, want := range map[string]Condition{
		"{equals: {entity: fr}}":      {Op: OpEquals, Field: "entity", Values: []any{"fr"}},
		"{equals: {remote: true}}":    {Op: OpEquals, Field: "remote", Values: []any{true}},
		"{equals: {day: 2030-01-02}}": {Op: OpEquals, Field: "day", Values: []any{"2030-01-02"}},
		"{in: {n: [1, 2]}}":           {Op: OpIn, Field: "n", Values: []any{int64(1), int64(2)}},
		"{not_in: {entity: [fr]}}":    {Op: OpNotIn, Field: "entity", Values: []any{"fr"}},
		"{has_tag: {item: special}}":  {Op: OpHasTag, Field: "item", Values: []any{"special"}},
		"{present: old_device}":       {Op: OpPresent, Field: "old_device"},
		"{lte: {amount: 5}}":          {Op: OpLTE, Field: "amount", Number: 5},
		"{gt: {amount: 5}}":           {Op: OpGT, Field: "amount", Number: 5},
		"{gte: {amount: 5}}":          {Op: OpGTE, Field: "amount", Number: 5},
		"{any: [{present: a}, {lt: {amount: 1}}]}": {Op: OpAny, Sub: []Condition{
			{Op: OpPresent, Field: "a"}, {Op: OpLT, Field: "amount", Number: 1}}},
		"{all: [{present: a}]}": {Op: OpAll, Sub: []Condition{{Op: OpPresent, Field: "a"}}},
	} {
		f, err := Parse([]byte(typed("    tasks: [{key: x, when: " + in + "}]\n")))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got := *f.Types[0].Tasks[0].When; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", in, got, want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	when := func(c string) string { return typed("    approvals: [{stage: 1, group: g, when: " + c + "}]\n") }
	field := func(f string) string { return typed("    fields: [" + f + "]\n") }
	for name, c := range map[string]struct{ doc, want string }{
		"empty":                 {"", "empty document"},
		"two documents":         {header + "---\n" + header, "more than one YAML document"},
		"wrong format":          {"format: trica-catalog\nversion: 1\n", "format is"},
		"wrong version":         {"format: trica-desk\nversion: 2\n", "version is 2"},
		"unknown top key":       {header + "queues: []\n", "queues not found"},
		"unknown nested key":    {typed("    approval: []\n"), "approval not found"},
		"unknown option key":    {field("{key: a, kind: choice, options: [{key: x, lable: {en: X}}]}"), "lable not found"},
		"duplicate option key":  {field("{key: a, kind: choice, options: [{key: x, key: y}]}"), "already defined"},
		"empty option":          {field("{key: a, kind: choice, options: [\"\"]}"), "needs a key"},
		"list option":           {field("{key: a, kind: choice, options: [[x]]}"), "a key or a mapping"},
		"duplicate key":         {header + "groups: {a: {}, a: {}}\n", "already defined"},
		"alias":                 {header + "groups:\n  a: &g {members: [x@example.com]}\n  b: *g\n", "anchors and aliases"},
		"unknown operator":      {when("{matches: {a: b}}"), "unknown operator"},
		"two operators":         {when("{present: a, equals: {a: b}}"), "exactly one operator"},
		"nested compound":       {when("{all: [{any: [{present: a}]}]}"), "one level"},
		"empty compound":        {when("{all: []}"), "list of conditions"},
		"two fields":            {when("{equals: {a: 1, b: 2}}"), "equals: {field: value}"},
		"in without list":       {when("{in: {a: b}}"), "list of values"},
		"decimal bound":         {when("{lt: {amount: 1.5}}"), "integer"},
		"textual bound":         {when("{gte: {amount: \"5\"}}"), "integer"},
		"float value":           {when("{equals: {a: 1.5}}"), "string, a boolean or an integer"},
		"tag not a string":      {when("{has_tag: {item: 3}}"), "wants a tag"},
		"present not a string":  {when("{present: [a]}"), "wants a field key"},
		"retention":             {typed("    retention: {keep_days: 30}\n"), "types[].retention: not supported by this version"},
		"restricted":            {typed("    restricted: false\n"), "types[].restricted: not supported"},
		"file field":            {field("{key: a, kind: file}"), "file: not supported by this version"},
		"object filter":         {field("{key: a, kind: object, source: requester_devices, filter: {hosting: x}}"), "fields[].filter: not supported by this version"},
		"unknown object source": {field("{key: a, kind: object, source: all_devices}"), `"all_devices" is not one of`},
		"send after approval":   {typed("    tasks: [{key: a, send: after_approval}]\n"), "after_approval: not supported"},
		"unknown field kind":    {field("{key: a, kind: colour}"), `"colour" is not one of`},
		"unknown adapter":       {header + "providers: {p: {adapter: fax}}\n", `"fax" is not one of`},
		"unknown in refused":    {typed("    retention: {days: 1}\n"), "days not found"},
		"unknown type of value": {typed("    watchers: {a: b}\n"), "cannot unmarshal"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
}

// A definitions file with an object field on a release that serves it is read.
func TestParseServesObjectFields(t *testing.T) {
	f, err := Parse([]byte(typed("    fields: [{key: pc, kind: object, source: requester_devices, share_with_provider: true}]\n")))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Types[0].Fields[0]; got.Kind != "object" || got.Source != SourceRequesterDevices || !got.ShareWithProvider {
		t.Fatalf("field = %+v", got)
	}
	defer func(old []string) { served = old }(served)
	served = []string{rel020}
	if _, err := Parse([]byte(typed("    fields: [{key: pc, kind: object, source: requester_devices}]\n"))); err == nil ||
		!strings.Contains(err.Error(), "not supported by this version") {
		t.Fatalf("a release that does not serve it: %v", err)
	}
}

// The parser stops at the grammar: rules on what the definitions say belong to validation.
func TestParseDoesNotValidateReferences(t *testing.T) {
	if _, err := Parse([]byte(typed("    approvals: [{stage: 1, group: nobody}]\n"))); err != nil {
		t.Fatal(err)
	}
}

// Every key of the Go structures has its entry in the grammar table, and no other.
func TestGrammarMatchesTheStructures(t *testing.T) {
	seen, leaves := map[string]bool{}, map[string]bool{}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		switch {
		case rt == reflect.TypeOf(Condition{}):
		case rt.Kind() == reflect.Pointer:
			walk(rt.Elem(), path)
		case rt.Kind() == reflect.Slice:
			walk(rt.Elem(), path+"[]")
		case rt.Kind() == reflect.Map && rt != reflect.TypeOf(Text{}) && rt != reflect.TypeOf(Keywords{}):
			walk(rt.Elem(), path+".*")
		case rt.Kind() == reflect.Struct:
			for i := range rt.NumField() {
				p := rt.Field(i).Tag.Get("yaml")
				if path != "" {
					p = path + "." + p
				}
				seen[p] = true
				if ft := rt.Field(i).Type; ft == reflect.TypeOf(Text{}) || ft == reflect.TypeOf(Keywords{}) || ft == reflect.TypeOf(&Condition{}) {
					leaves[p] = true
				}
				walk(rt.Field(i).Type, p)
			}
		}
	}
	walk(reflect.TypeOf(File{}), "")
	for p := range seen {
		if _, ok := grammar[p]; !ok {
			t.Errorf("%s has no entry in the grammar", p)
		}
	}
	for p, r := range grammar {
		if !seen[p] {
			t.Errorf("%s is in the grammar and in no structure", p)
		}
		if r.leaf != leaves[p] {
			t.Errorf("%s: leaf is %v in the grammar", p, r.leaf)
		}
		if r.since == "" {
			t.Errorf("%s: no release", p)
		}
	}
}

func TestReadPathMerges(t *testing.T) {
	write := func(t *testing.T, files map[string]string) string {
		dir := t.TempDir()
		for n, body := range files {
			if err := os.WriteFile(filepath.Join(dir, n), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	dir := write(t, map[string]string{
		"a.yaml":  header + "revision: 3\ngroups: {one: {}}\n",
		"b.yml":   header + "groups: {two: {}}\n",
		".x.yaml": "not read", "notes.txt": "not read",
	})
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, files, err := ReadPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.Revision != 3 || len(b.Groups) != 2 || !reflect.DeepEqual(files, []string{"a.yaml", "b.yml"}) {
		t.Errorf("%v %+v", files, b)
	}
	if _, _, err := ReadPath(filepath.Join(dir, "a.yaml")); err != nil {
		t.Errorf("a single file: %v", err)
	}

	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"no file":       {map[string]string{}, "no *.yaml"},
		"no revision":   {map[string]string{"a.yaml": header}, "positive revision"},
		"negative":      {map[string]string{"a.yaml": header + "revision: -1\n"}, "positive revision"},
		"two revisions": {map[string]string{"a.yaml": header + "revision: 1\n", "b.yaml": header + "revision: 2\n"}, "already declared in a.yaml"},
		"same group":    {map[string]string{"a.yaml": header + "revision: 1\ngroups: {g: {}}\n", "b.yaml": header + "groups: {g: {}}\n"}, `b.yaml: group "g" is already declared`},
		"bad files":     {map[string]string{"a.yaml": "x: 1\n", "b.yaml": ""}, "b.yaml: empty document"},
		"too large":     {map[string]string{"a.yaml": header + "#" + strings.Repeat("x", MaxBytes)}, "larger than"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := ReadPath(write(t, c.files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
	if _, _, err := ReadPath(filepath.Join(dir, "absent")); err == nil {
		t.Error("an absent path was read")
	}
}

// The new keys load through the real check, whole: the format of 0.2.3.
func TestParseCategoriesKeywordsAndGeneral(t *testing.T) {
	doc := header + `categories:
  - {key: hw, title: {en: Hardware, fr: Matériel}, description: {en: Devices}, icon: laptop}
types:
  - key: t
    category: hw
    keywords: {en: [laptop, pc], fr: [ordinateur]}
    general: true
`
	f, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Categories) != 1 || f.Categories[0].Icon != "laptop" || f.Categories[0].Title["fr"] != "Matériel" {
		t.Errorf("categories = %+v", f.Categories)
	}
	if ty := f.Types[0]; ty.Category != "hw" || !ty.General || !reflect.DeepEqual(ty.Keywords["fr"], []string{"ordinateur"}) {
		t.Errorf("type = %+v", ty)
	}
	// A file of today, without them, is read as before.
	if f, err = Parse([]byte(typed("    kind: request\n"))); err != nil || len(f.Categories) != 0 || f.Types[0].Category != "" {
		t.Errorf("without the new keys: %+v %v", f, err)
	}
}

// Serving 0.2.3 does not open the keys of the later releases.
func TestParseStillRefusesLaterKeys(t *testing.T) {
	doc := typed("    fields: [{key: f, kind: file, label: {en: F}}]\n")
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "not supported by this version") {
		t.Errorf("a file field: %v", err)
	}
	if _, err := Parse([]byte(typed("    retention: {keep_days: 1}\n"))); err == nil || !strings.Contains(err.Error(), "types[].retention: not supported") {
		t.Errorf("retention: %v", err)
	}
}

func TestParseRefusesGeneralThatIsNotABoolean(t *testing.T) {
	for _, v := range []string{"yes please", "[true]", "{a: b}", "'true'"} {
		_, err := Parse([]byte(typed("    general: " + v + "\n")))
		if err == nil || !strings.Contains(err.Error(), "types[].general") {
			t.Errorf("general: %s: %v", v, err)
		}
	}
}
