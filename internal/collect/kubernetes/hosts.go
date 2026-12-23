package kubernetes

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// hostTable is options.links_hosts, normalised: which application answers at a
// name or an address outside the cluster's namespaces.
type hostTable struct {
	// names are keyed by host name or by pattern, matched as written.
	names  map[string]string
	ranges map[netip.Prefix]string
}

// hostName is a DNS name, or a pattern of one.
var hostName = regexp.MustCompile(`^[a-z0-9_*-]+(\.[a-z0-9_*-]+)*$`)

// numeric is what was meant as an address: a last label of digits.
var numeric = regexp.MustCompile(`(^|\.)[0-9]+$`)

func normalName(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

// newHostTable reads options.links_hosts. An entry that cannot be meant is an
// error, so that a typo does not silently link nothing.
func newHostTable(entries map[string]string) (hostTable, error) {
	t := hostTable{names: map[string]string{}, ranges: map[netip.Prefix]string{}}
	names := keys(entries)
	sort.Strings(names)
	for _, key := range names {
		app := slug(entries[key])
		if app == "" || app == platformApplication {
			return t, fmt.Errorf("option links_hosts: %q needs an application other than %q", key, platformApplication)
		}
		k := strings.TrimSpace(key)
		p, err := netip.ParsePrefix(k)
		if err != nil {
			if a, aerr := netip.ParseAddr(k); aerr == nil && a.Zone() == "" {
				p, err = netip.PrefixFrom(a, a.BitLen()), nil
			}
		}
		if err == nil {
			if p.Bits() == 0 {
				return t, fmt.Errorf("option links_hosts: %q is every address", key)
			}
			p = p.Masked()
			if _, ok := t.ranges[p]; ok {
				return t, fmt.Errorf("option links_hosts names %s twice", p)
			}
			t.ranges[p] = app
			continue
		}
		name := normalName(k)
		if !hostName.MatchString(name) || numeric.MatchString(name) || strings.Trim(name, "*.") == "" {
			return t, fmt.Errorf("option links_hosts: %q is not a host name, a pattern, an address or a CIDR", key)
		}
		if _, ok := t.names[name]; ok {
			return t, fmt.Errorf("option links_hosts names %q twice", name)
		}
		t.names[name] = app
	}
	return t, nil
}

// name is the application at a host name or pattern: the entry written the
// same way. A pattern is never expanded to the names it covers.
func (t hostTable) name(s string) string { return t.names[normalName(s)] }

// cidr is the application of the narrowest entry that holds the whole range,
// and the range as it is written back. A range wider than an entry is not that
// entry's: a rule open to a network does not name what is in it.
func (t hostTable) cidr(s string) (app, written string) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil {
			return "", ""
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	p = p.Masked()
	best := -1
	for r, a := range t.ranges {
		if r.Bits() <= p.Bits() && r.Bits() > best && r.Contains(p.Addr()) {
			app, best = a, r.Bits()
		}
	}
	return app, p.String()
}
