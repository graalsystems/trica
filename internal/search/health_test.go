package search_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/search"
	"github.com/graalsystems/trica/internal/testdb"
	"github.com/graalsystems/trica/pkg/sdk"
)

// health:<tone> finds the workload words of that tone on a component_instance;
// any other word, and hardware health, match the stored word.
func TestSearchHealth(t *testing.T) {
	st := testdb.New(t)
	reg := schema.Builtin()
	e := &reconcile.Engine{Store: st, Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return t0 }}
	b := sdk.NewBatch("declare:health", sdk.ScopeFull)
	b.Confidence = sdk.Declared
	b.ObservedAt = t0
	for _, w := range []string{"Healthy", "Progressing", "Suspended", "Degraded", "Missing", "Unknown", "Paused", "warning"} {
		b.Object("i-"+w, "component_instance").Identify("key", "i-"+w).Set("health", w)
	}
	b.Object("i-none", "component_instance").Identify("key", "i-none")
	for _, w := range []string{"ok", "warning", "critical", "unknown"} {
		b.Object("d-"+w, "device").Identify("name", "d-"+w).Set("health", w)
	}
	if _, err := e.Apply(context.Background(), b, "", ""); err != nil {
		t.Fatal(err)
	}
	s := &search.Searcher{Store: st}

	cases := []struct {
		q    string
		want []string
	}{
		{"health:ok", []string{"d-ok", "i-Healthy"}},
		{"health:OK", []string{"d-ok", "i-Healthy"}},
		{"health:warning", []string{"d-warning", "i-Progressing", "i-warning"}},
		{"health:critical", []string{"d-critical", "i-Degraded", "i-Missing"}},
		{"health:unknown", []string{"d-unknown", "i-Paused", "i-Suspended", "i-Unknown"}},
		{"health:critical,ok", []string{"d-critical", "d-ok", "i-Degraded", "i-Healthy", "i-Missing"}},
		{"health:degraded", []string{"i-Degraded"}},
		{"health:DEGRADED", []string{"i-Degraded"}},
		{"health:suspended", []string{"i-Suspended"}},
		{"health:paused", []string{"i-Paused"}},
		{"health:Degr*", []string{"i-Degraded"}},
		{"type:device health:critical", []string{"d-critical"}},
		{"health!=critical,warning,unknown", []string{"d-ok", "i-Healthy", "i-none"}},
		{"-health:ok health:ok,warning", []string{"d-warning", "i-Progressing", "i-warning"}},
	}
	for _, tc := range cases {
		t.Run(tc.q, func(t *testing.T) {
			r, err := s.Search(context.Background(), tc.q, search.Page{})
			if err != nil {
				t.Fatal(err)
			}
			if got := sorted(names(r)); fmt.Sprint(got) != fmt.Sprint(sorted(tc.want)) {
				t.Errorf("got %v, want %v", got, sorted(tc.want))
			}
		})
	}
}
