package desk

// What somebody may ask for: the request types of the definitions in force that they may
// file, for themself or for somebody else.

import (
	"context"
	"errors"
	"slices"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

// Choice is one value a choice field takes, as a form shows it.
type Choice struct {
	Key        string
	Label      Text
	PriceCents *int64
	Currency   string
	Tags       []string
}

// Offered is a request type as somebody may file it.
type Offered struct {
	Type *RequestType
	// Choices are the values of the choice fields, by field key, whether they are written
	// in the field or in a catalog.
	Choices          map[string][]Choice
	MayFile          bool
	MayFileForOthers bool
}

func (b *Bundle) offered(t *RequestType, email string) Offered {
	allowed := func(groups []string) bool { return slices.Contains(groups, Everyone) || b.people(groups...)[email] }
	o := Offered{Type: t, Choices: map[string][]Choice{}, MayFile: allowed(t.Filing.By), MayFileForOthers: allowed(t.Filing.OnBehalf)}
	for i := range t.Fields {
		if f := &t.Fields[i]; f.Kind == "choice" || f.Kind == "multi_choice" {
			o.Choices[f.Key] = b.offeredChoices(f)
		}
	}
	return o
}

func (b *Bundle) offeredChoices(f *Field) []Choice {
	out := []Choice{}
	for _, o := range f.Options {
		out = append(out, Choice{Key: o.Key, Label: o.Label, Tags: o.Tags})
	}
	for _, it := range b.Catalogs[f.Catalog] {
		out = append(out, Choice(it))
	}
	return out
}

// Listing is the home of the portal for one caller: the types they may file and the
// categories the definitions declare.
type Listing struct {
	// Revision is that of the definitions in force: 0 while none ever was.
	Revision int
	Types    []Offered
	// Categories are all the declared ones, in display order, whatever the caller may file:
	// they carry no type.
	Categories []Category
}

// Catalogue returns the types of the definitions in force that p may file, in the order
// they are declared, with the revision in force: 0 and nothing while none ever was.
func (e *Engine) Catalogue(ctx context.Context, p *auth.Principal) (int, []Offered, error) {
	l, err := e.Listing(ctx, p)
	return l.Revision, l.Types, err
}

// Listing is Catalogue with the declared categories.
func (e *Engine) Listing(ctx context.Context, p *auth.Principal) (Listing, error) {
	none := Listing{Types: []Offered{}, Categories: []Category{}}
	email, err := e.Store.identify(ctx, p)
	if err != nil {
		return none, err
	}
	d, err := e.definitions(ctx, e.Store.DB.Pool)
	if errors.Is(err, ErrNoDefinitions) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	out := Listing{Revision: d.Revision, Types: []Offered{}, Categories: append([]Category{}, d.Bundle.Categories...)}
	for i := range d.Bundle.Types {
		if o := d.Bundle.offered(&d.Bundle.Types[i], email); o.MayFile || o.MayFileForOthers {
			out.Types = append(out.Types, o)
		}
	}
	return out, nil
}

// Describe returns one type of the catalogue of p, store.ErrNotFound for one that does not
// exist or that p may not file.
func (e *Engine) Describe(ctx context.Context, key string, p *auth.Principal) (int, *Offered, error) {
	revision, all, err := e.Catalogue(ctx, p)
	if err != nil {
		return 0, nil, err
	}
	for i := range all {
		if all[i].Type.Key == key {
			return revision, &all[i], nil
		}
	}
	return 0, nil, store.ErrNotFound
}
