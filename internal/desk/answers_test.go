package desk

import (
	"errors"
	"strings"
	"testing"
)

func soundBundle(t *testing.T) (*Bundle, *RequestType) {
	t.Helper()
	f, err := Parse([]byte(sound))
	if err != nil {
		t.Fatal(err)
	}
	b, err := merge([]*File{f}, []string{"a.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	return b, &b.Types[0]
}

// The answers an object field takes: one device by its identifier, or words, never both.
func TestFillObjectAnswers(t *testing.T) {
	b, typ := soundBundle(t)
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	base := func(pc any) map[string]any {
		return map[string]any{"item": "laptop", "entity": "fr", "pc": pc}
	}
	ok := map[string]struct {
		pc      any
		want    map[string]any
		pending string
	}{
		"an id":         {map[string]any{"id": id}, map[string]any{"id": id}, id},
		"words":         {map[string]any{"text": "  the grey one \r\n"}, map[string]any{"text": "the grey one"}, ""},
		"typed strings": {map[string]string{"text": "old"}, map[string]any{"text": "old"}, ""},
	}
	for name, c := range ok {
		t.Run(name, func(t *testing.T) {
			f, err := b.fill(typ, base(c.pc))
			if err != nil {
				t.Fatal(err)
			}
			got, _ := f.form["pc"].(map[string]any)
			if len(got) != len(c.want) || got["id"] != c.want["id"] || got["text"] != c.want["text"] {
				t.Fatalf("form = %v, want %v", f.form["pc"], c.want)
			}
			if f.devices["pc"] != c.pending {
				t.Fatalf("pending id %q, want %q", f.devices["pc"], c.pending)
			}
			if _, read := f.answers.Values["pc"]; read {
				t.Fatal("a condition can read an object answer")
			}
		})
	}
	refused := map[string]any{
		"both":            map[string]any{"id": id, "text": "x"},
		"neither":         map[string]any{},
		"another key":     map[string]any{"name": "x"},
		"an id and a key": map[string]any{"id": id, "name": "x"},
		"an id not text":  map[string]any{"id": 3},
		"words not text":  map[string]any{"text": 3},
		"a bare string":   id,
		"a number":        3,
		"a control char":  map[string]any{"text": "a\x00b"},
		"words too long":  map[string]any{"text": strings.Repeat("x", 501)},
		"a list of an id": []any{id},
	}
	for name, pc := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			_, err := b.fill(typ, base(pc))
			var bad *InvalidForm
			if !errors.As(err, &bad) || len(bad.Errors) != 1 || bad.Errors[0].Field != "pc" {
				t.Fatalf("error %v, want one refusal of pc", err)
			}
			if strings.Contains(err.Error(), id) {
				t.Fatal("the refusal quotes the answer")
			}
		})
	}
}

// Empty words are no answer; a required object field then asks for one. A form with no
// object field is read as before.
func TestFillObjectRequiredAndAbsent(t *testing.T) {
	b, typ := soundBundle(t)
	f, err := b.fill(typ, map[string]any{"item": "laptop", "entity": "fr", "pc": map[string]any{"text": "  "}})
	if err != nil || f.form["pc"] != nil || len(f.devices) != 0 {
		t.Fatalf("empty words: %v %v", f, err)
	}
	b.Types[0].Fields[4].Required = true
	if _, err := b.fill(typ, map[string]any{"item": "laptop", "entity": "fr"}); err == nil || !strings.Contains(err.Error(), "pc: is required") {
		t.Fatalf("required: %v", err)
	}
}

// The plan of a request read on a command line takes an object answer as words.
func TestPlanReadsObjectAsWords(t *testing.T) {
	b, typ := soundBundle(t)
	a, _, _, err := b.read(typ, map[string]string{"item": "laptop", "entity": "fr", "pc": "the grey one"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Values["pc"] != "the grey one" {
		t.Fatalf("values = %v", a.Values)
	}
}

// A filed form holds the copy of the device; reading it back accepts it, a submission never.
func TestRefillAcceptsTheStoredCopyOnly(t *testing.T) {
	b, typ := soundBundle(t)
	copy := map[string]any{"id": "0f8fad5b-d9cb-469f-a165-70867728950e", "name": "pc-1", "model": "M", "os": "OS 1", "serial": "S1"}
	form := func() map[string]any { return map[string]any{"item": "laptop", "entity": "fr", "pc": copy} }
	f, err := b.refill(typ, form())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := f.form["pc"].(map[string]any); got["serial"] != "S1" || len(f.devices) != 0 {
		t.Fatalf("form = %v, pending %v", f.form["pc"], f.devices)
	}
	if _, err := b.fill(typ, form()); err == nil || !strings.Contains(err.Error(), "wants an id or a text") {
		t.Fatalf("a submission with the stored copy: %v", err)
	}
	partial := map[string]any{"id": copy["id"], "name": "forged"}
	if _, err := b.refill(typ, map[string]any{"item": "laptop", "entity": "fr", "pc": partial}); err == nil {
		t.Fatal("a partial copy was read back")
	}
}
