package kubernetes

import (
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// ciliumResource is Cilium's namespaced policy, listed when the target asks
// for it. CiliumClusterwideNetworkPolicies are not read.
var ciliumResource = schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"}

// ciliumRule is what is read of one rule of a CiliumNetworkPolicy.
type ciliumRule struct {
	EndpointSelector *metav1.LabelSelector `json:"endpointSelector"`
	Egress           []struct {
		ToFQDNs []struct {
			MatchName    string `json:"matchName"`
			MatchPattern string `json:"matchPattern"`
		} `json:"toFQDNs"`
		ToCIDR    []string `json:"toCIDR"`
		ToCIDRSet []struct {
			CIDR string `json:"cidr"`
		} `json:"toCIDRSet"`
	} `json:"egress"`
}

// ciliumRules reads spec and specs. It is a custom resource: any field may
// have the wrong type.
func ciliumRules(u *unstructured.Unstructured) ([]ciliumRule, error) {
	var raw []any
	if spec, ok := u.Object["spec"]; ok {
		raw = append(raw, spec)
	}
	if specs, ok := u.Object["specs"]; ok && specs != nil {
		list, ok := specs.([]any)
		if !ok {
			return nil, fmt.Errorf("specs: not a list")
		}
		raw = append(raw, list...)
	}
	out := make([]ciliumRule, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("spec: not an object")
		}
		var rule ciliumRule
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(m, &rule); err != nil {
			return nil, fmt.Errorf("spec: %w", err)
		}
		out = append(out, rule)
	}
	return out, nil
}

// endpointSelector turns the selector of a rule of a namespace into one of pod
// labels. Cilium prefixes a label with where it comes from, and may name the
// namespace. A selector of anything else matches no pod template.
func endpointSelector(s *metav1.LabelSelector, namespace string) (labels.Selector, error) {
	plain := func(key string) string {
		return strings.TrimPrefix(strings.TrimPrefix(key, "k8s:"), "any:")
	}
	out := &metav1.LabelSelector{MatchLabels: map[string]string{}}
	for k, v := range s.MatchLabels {
		key := plain(k)
		if key == "io.kubernetes.pod.namespace" && v == namespace {
			continue
		}
		// A key that no pod can carry selects nothing.
		if strings.Contains(key, ":") {
			return labels.Nothing(), nil
		}
		out.MatchLabels[key] = v
	}
	for _, e := range s.MatchExpressions {
		e.Key = plain(e.Key)
		if strings.Contains(e.Key, ":") {
			return labels.Nothing(), nil
		}
		out.MatchExpressions = append(out.MatchExpressions, e)
	}
	return metav1.LabelSelectorAsSelector(out)
}

// ciliumEgress looks up in options.links_hosts what the egress rules of the
// CiliumNetworkPolicies name: FQDNs and CIDRs (options.links_cilium). Deny
// rules, entities, endpoints and services are not evidence here.
func (x *builder) ciliumEgress() {
	pods := x.podSets()
	list := x.snap.ciliumPolicies
	sort.Slice(list, func(i, j int) bool {
		if list[i].GetNamespace() != list[j].GetNamespace() {
			return list[i].GetNamespace() < list[j].GetNamespace()
		}
		return list[i].GetName() < list[j].GetName()
	})
	for i := range list {
		u := &list[i]
		name := u.GetNamespace() + "/" + u.GetName()
		bad := func(err error) { x.snap.problems.add("ciliumnetworkpolicies.cilium.io %s: %v", name, err) }
		rules, err := ciliumRules(u)
		if err != nil {
			bad(err)
			continue
		}
		for _, r := range rules {
			if r.EndpointSelector == nil {
				continue // a rule of the nodes
			}
			selector, err := endpointSelector(r.EndpointSelector, u.GetNamespace())
			if err != nil {
				bad(err)
				continue
			}
			subjects := x.egressSubjects(pods, u.GetNamespace(), selector)
			allow := func(app, to string) {
				for _, s := range subjects {
					x.allow(s, app, evidenceFQDNPolicy, "CiliumNetworkPolicy "+name+" to "+to)
				}
			}
			for _, e := range r.Egress {
				for _, f := range e.ToFQDNs {
					for _, host := range []string{f.MatchName, f.MatchPattern} {
						allow(x.cfg.hosts.name(host), normalName(host))
					}
				}
				for _, c := range e.ToCIDR {
					allow(x.cfg.hosts.cidr(c))
				}
				for _, c := range e.ToCIDRSet {
					allow(x.cfg.hosts.cidr(c.CIDR))
				}
			}
		}
	}
}
