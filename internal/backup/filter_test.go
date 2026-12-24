package backup

import (
	"strings"
	"testing"
)

func TestFilterList(t *testing.T) {
	entries := []struct {
		line    string
		keep    bool // on a target without the extensions
		present bool // on a target that has them
	}{
		{"; Archive created at 2026-01-01", false, false},
		{"7; 2615 2200 SCHEMA - public pg_database_owner", false, false},
		{"3500; 0 0 COMMENT - SCHEMA public pg_database_owner", false, false},
		{"6; 2615 16400 SCHEMA - metric_helpers postgres", false, false},
		{"2; 3079 16401 EXTENSION - pg_trgm ", true, false},
		{"3; 3079 16402 EXTENSION - btree_gist ", true, false},
		{"4; 3079 16403 EXTENSION - pg_stat_statements ", false, false},
		{"3501; 0 0 COMMENT - EXTENSION pg_trgm ", false, false},
		{"240; 1255 16500 FUNCTION public trica_inet(text) trica", true, true},
		{"241; 1255 16501 FUNCTION metric_helpers get_btree_bloat_approx() postgres", false, false},
		{"216; 1259 16600 TABLE public objects trica", true, true},
		{"3400; 0 16600 TABLE DATA public objects trica", true, true},
		{"3450; 0 0 SEQUENCE SET public goose_db_version_id_seq trica", true, true},
		{"3460; 2606 16700 FK CONSTRAINT public claims claims_object_id_fkey trica", true, true},
		{"3600; 0 0 ACL - SCHEMA user_management postgres", false, false},
	}
	for _, have := range []bool{false, true} {
		present := map[string]bool{}
		if have {
			present = map[string]bool{"pg_trgm": true, "btree_gist": true}
		}
		var list strings.Builder
		for _, e := range entries {
			list.WriteString(e.line + "\n")
		}
		got := "\n" + string(filterList([]byte(list.String()), present))
		for _, e := range entries {
			want := e.keep
			if have {
				want = e.present
			}
			if kept := strings.Contains(got, "\n"+e.line+"\n"); kept != want {
				t.Errorf("extensions present %v: %q kept = %v, want %v", have, e.line, kept, want)
			}
		}
	}
}
