package schema

import (
	"reflect"
	"testing"
)

func TestReliesOnDefinition(t *testing.T) {
	rt, err := Builtin().Relation(ReliesOn)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Impact != ImpactNone {
		t.Errorf("impact %q: an evidence link must move no impact", rt.Impact)
	}
	if want := []string{"application", "component", "component_instance", "workload"}; !reflect.DeepEqual(rt.From, want) {
		t.Errorf("from %v, want %v", rt.From, want)
	}
	if want := []string{"application", "component", "component_instance", "endpoint"}; !reflect.DeepEqual(rt.To, want) {
		t.Errorf("to %v, want %v", rt.To, want)
	}
	ev, re, lv := rt.Attributes["evidence"], rt.Attributes["reasons"], rt.Attributes["level"]
	if ev == nil || re == nil || lv == nil || len(rt.Attributes) != 3 {
		t.Fatalf("attributes %v, want evidence, reasons and level", rt.Attributes)
	}
	want := []string{"argocd_application", "argocd_resource", "registry", "storage", "ingress", "network_policy", "fqdn_policy"}
	if ev.Kind != List || !reflect.DeepEqual(ev.Values, want) {
		t.Errorf("evidence: kind %s values %v, want a list of %v", ev.Kind, ev.Values, want)
	}
	if re.Kind != List || len(re.Values) != 0 {
		t.Errorf("reasons: kind %s values %v, want a free list", re.Kind, re.Values)
	}
	if lv.Kind != Enum || !reflect.DeepEqual(lv.Values, []string{"high", "medium", "low"}) {
		t.Errorf("level: kind %s values %v", lv.Kind, lv.Values)
	}
}

func TestNormalizeListValues(t *testing.T) {
	controlled := &Attribute{Name: "evidence", Kind: List, Values: []string{"ingress", "registry"}}
	got, err := Normalize(controlled, []any{"Registry", "ingress", "registry"})
	if err != nil || !reflect.DeepEqual(got, []string{"ingress", "registry"}) {
		t.Errorf("got %v, %v, want a sorted set", got, err)
	}
	for _, bad := range []any{[]string{"registry", "nope"}, []any{""}, "registry"} {
		if got, err := Normalize(controlled, bad); err == nil {
			t.Errorf("%v: accepted as %v", bad, got)
		}
	}
	// A list without Values stays free, duplicates included.
	free := &Attribute{Name: "reasons", Kind: List}
	got, err = Normalize(free, []string{"b", "A", "b"})
	if err != nil || !reflect.DeepEqual(got, []string{"A", "b", "b"}) {
		t.Errorf("free list: got %v, %v", got, err)
	}
}
