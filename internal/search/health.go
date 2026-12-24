package search

import (
	"slices"
	"strings"

	"github.com/graalsystems/trica/internal/tql"
)

// workloadHealth gives the health of each word a component_instance may report
// (Argo CD). Progressing is a rollout not finished yet, so a warning; Suspended
// is a pause somebody asked for, so neither a fault nor proof of health. Words
// absent from this map are unknown. The console has the same table:
// web/src/inventory/testdata/workload-health.json holds it for both sides.
var workloadHealth = map[string]string{
	"Healthy":     "ok",
	"Progressing": "warning",
	"Suspended":   "unknown",
	"Degraded":    "critical",
	"Missing":     "critical",
	"Unknown":     "unknown",
}

// health is compare for health:, which also reads ok, warning, critical and
// unknown as the health of a component_instance's workload word.
func (c *compiler) health(p tql.Pred) (string, error) {
	eq := p
	eq.Op = tql.OpEq
	s, err := c.compare(eq, "o.attrs->>'health'", "o.attrs->'health'")
	if err != nil {
		return "", err
	}
	for _, v := range p.Values {
		if w := c.workload(strings.ToLower(v)); w != "" {
			s += " OR o.type = 'component_instance' AND " + w
		}
	}
	if p.Op == tql.OpNe {
		s = "(" + s + ") IS NOT TRUE"
	}
	return s, nil
}

// workload is the condition on the workload words of a tone, "" when tone is
// not a health. Workload words are matched as written, like the console does.
func (c *compiler) workload(tone string) string {
	var of, others []string
	for word, t := range workloadHealth {
		if t == tone {
			of = append(of, word)
		} else if t != "unknown" {
			others = append(others, word)
		}
	}
	slices.Sort(of)
	slices.Sort(others)
	switch tone {
	case "ok", "warning", "critical":
		return "o.attrs->>'health' = ANY(" + c.arg(of) + "::text[])"
	case "unknown":
		// Every word that says nothing else: the hardware words are read as
		// they are, and an instance with no health at all matches nothing.
		return "o.attrs->>'health' <> ALL(" + c.arg(others) + "::text[]) AND " +
			"lower(o.attrs->>'health') NOT IN ('ok', 'warning', 'critical', 'absent')"
	}
	return ""
}
