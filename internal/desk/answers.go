package desk

// The answers of a form: checked against the fields of a type, put in one canonical shape,
// and fingerprinted, so that what was decided on can be named.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Lengths of a text answer, in characters, when the field sets none.
const (
	defaultTextLength     = 500
	defaultLongTextLength = 4000
)

// FieldError is what is wrong with one answer. It never quotes the answer.
type FieldError struct {
	Field   string
	Message string
}

// InvalidForm is a submission that the type does not accept.
type InvalidForm struct {
	Errors []FieldError
}

func (e *InvalidForm) Error() string {
	said := make([]string, len(e.Errors))
	for i, f := range e.Errors {
		said[i] = f.Field + ": " + f.Message
	}
	return "desk: invalid-form: " + strings.Join(said, "; ")
}

func (e *InvalidForm) add(field, format string, a ...any) {
	e.Errors = append(e.Errors, FieldError{Field: field, Message: fmt.Sprintf(format, a...)})
}

// filled is the form of a type, checked.
type filled struct {
	// form holds the answers in their canonical shape: a string, an int64, a bool or a
	// list of choice keys in the order the field declares them. Nothing for no answer.
	form map[string]any
	// answers is what the conditions read.
	answers  Answers
	amount   *int64
	currency string
	// item is the label of what was chosen, when the amount comes from a catalog.
	item string
	// files are the identifiers of the uploads each file field answers with. They are no
	// part of the form: what enters a digest is their content (DecisionDigest).
	files map[string][]string
}

// fill checks the answers to a type against its fields.
func (b *Bundle) fill(t *RequestType, given map[string]any) (*filled, error) {
	f := &filled{form: map[string]any{}, answers: Answers{Values: map[string]any{}, Tags: map[string][]string{}},
		files: map[string][]string{}}
	bad := &InvalidForm{}
	left := maps.Clone(given)
	for i := range t.Fields {
		field := &t.Fields[i]
		raw := left[field.Key]
		delete(left, field.Key)
		if field.Kind == "file" {
			ids, err := uploadIDs(raw)
			if err != nil {
				bad.add(field.Key, "%s", err)
			} else if len(ids) > 0 {
				f.files[field.Key] = ids
				f.answers.Values[field.Key] = int64(len(ids))
			}
			continue
		}
		value, chosen, err := b.value(field, raw)
		if err != nil {
			bad.add(field.Key, "%s", err)
			continue
		}
		if value == nil {
			if field.Required {
				bad.add(field.Key, "is required")
			}
			continue
		}
		f.form[field.Key] = value
		f.answers.Values[field.Key] = value
		for _, c := range chosen {
			f.answers.Tags[field.Key] = append(f.answers.Tags[field.Key], c.tags...)
		}
		if field.Key != t.AmountFrom {
			continue
		}
		if n, ok := value.(int64); ok {
			f.amount, f.currency = &n, field.Currency
		} else if len(chosen) == 1 {
			for _, it := range b.Catalogs[field.Catalog] {
				if it.Key == chosen[0].key {
					f.amount, f.currency, f.item = it.PriceCents, it.Currency, it.Label["en"]
				}
			}
		}
		if f.amount != nil {
			f.answers.Values[amountKey] = *f.amount
		}
	}
	for _, k := range slices.Sorted(maps.Keys(left)) {
		bad.add(k, "the type has no such field")
	}
	// The counts read the other answers, so they are checked when all are known.
	for i := range t.Fields {
		field := &t.Fields[i]
		if field.Kind != "file" || slices.ContainsFunc(bad.Errors, func(e FieldError) bool { return e.Field == field.Key }) {
			continue
		}
		n, least, most := len(f.files[field.Key]), field.MinFileCount(f.answers), field.MaxFileCount()
		switch {
		case n < least:
			bad.add(field.Key, "needs at least %d file(s), %d given", least, n)
		case n > most:
			bad.add(field.Key, "takes at most %d file(s), %d given", most, n)
		}
	}
	if len(bad.Errors) > 0 {
		return nil, bad
	}
	return f, nil
}

// uploadIDs reads the answer of a file field: a list of identifiers of uploads, each once.
func uploadIDs(raw any) ([]string, error) {
	var items []any
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case []any:
		items = v
	case []string:
		for _, s := range v {
			items = append(items, s)
		}
	default:
		return nil, fmt.Errorf("wants a list of uploads")
	}
	var out []string
	for _, it := range items {
		s, ok := it.(string)
		if !ok || !uuidPattern.MatchString(s) {
			return nil, fmt.Errorf("wants the identifiers of uploads")
		}
		if s = strings.ToLower(s); slices.Contains(out, s) {
			return nil, fmt.Errorf("names an upload twice")
		}
		out = append(out, s)
	}
	return out, nil
}

// value reads one answer as decoded from JSON. It returns nil when there is no answer.
func (b *Bundle) value(f *Field, raw any) (any, []choice, error) {
	if raw == nil {
		return nil, nil, nil
	}
	pick := func(key any) (choice, error) {
		s, ok := key.(string)
		all := b.choices(f)
		if i := slices.IndexFunc(all, func(c choice) bool { return c.key == s }); ok && i >= 0 {
			return all[i], nil
		}
		return choice{}, fmt.Errorf("not one of its choices")
	}
	switch f.Kind {
	case "text", "long_text":
		s, ok := raw.(string)
		if !ok {
			return nil, nil, fmt.Errorf("wants a text")
		}
		limit := f.MaxLength
		if limit == 0 {
			limit = defaultTextLength
			if f.Kind == "long_text" {
				limit = defaultLongTextLength
			}
		}
		s, err := cleanText(s, limit, f.Kind == "long_text")
		if err != nil || s == "" {
			return nil, nil, err
		}
		return s, nil, nil
	case "choice":
		if raw == "" {
			return nil, nil, nil
		}
		c, err := pick(raw)
		if err != nil {
			return nil, nil, err
		}
		return c.key, []choice{c}, nil
	case "multi_choice":
		var keys []any
		switch v := raw.(type) {
		case []any:
			keys = v
		case []string:
			for _, k := range v {
				keys = append(keys, k)
			}
		default:
			return nil, nil, fmt.Errorf("wants a list of choices")
		}
		if len(keys) == 0 {
			return nil, nil, nil
		}
		picked := map[string]bool{}
		for _, k := range keys {
			c, err := pick(k)
			if err != nil {
				return nil, nil, err
			}
			picked[c.key] = true
		}
		var out []string
		var chosen []choice
		for _, c := range b.choices(f) {
			if picked[c.key] {
				out, chosen = append(out, c.key), append(chosen, c)
			}
		}
		return out, chosen, nil
	case "number", "amount":
		n, ok := integer(raw)
		if !ok || (f.Kind == "amount" && n < 0) {
			return nil, nil, fmt.Errorf("wants a whole number (cents for an amount)")
		}
		return n, nil, nil
	case "boolean":
		v, ok := raw.(bool)
		if !ok {
			return nil, nil, fmt.Errorf("wants true or false")
		}
		return v, nil, nil
	case "date":
		s, ok := raw.(string)
		if ok && s == "" {
			return nil, nil, nil
		}
		if _, err := time.Parse(time.DateOnly, s); !ok || err != nil {
			return nil, nil, fmt.Errorf("wants a date (YYYY-MM-DD)")
		}
		return s, nil, nil
	}
	return nil, nil, fmt.Errorf("a %s field is not served by this version", f.Kind)
}

// cleanText trims a text and writes its line ends one way, refusing what a database or a
// screen would not take.
func cleanText(s string, limit int, lines bool) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) && (!lines || (r != '\n' && r != '\t')) {
			return "", fmt.Errorf("holds a control character")
		}
	}
	if utf8.RuneCountInString(s) > limit {
		return "", fmt.Errorf("is longer than %d characters", limit)
	}
	return s, nil
}

// FormDigest is the SHA-256 of a form in its canonical shape: as JSON with its keys in
// order. It gives the same for a form and for that form read back from the database, when
// that one is decoded with json.Number.
func FormDigest(form map[string]any) (string, error) {
	raw, err := json.Marshal(form)
	if err != nil {
		return "", fmt.Errorf("desk: form: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
