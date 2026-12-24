package kubernetes

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// This file deduces the evidence links the egress rules show: what a workload
// is allowed to reach. Every source of egress rules records through allow, so
// that one cap bounds the links of a subject, whatever the rules say.

// defaultLinksPerSubject is options.links_max_per_subject when unset.
const defaultLinksPerSubject = 20

// finding is what the egress rules say of one subject and one application.
type finding struct{ evidence, reasons map[string]bool }

// capped is a subject that had more links than the cap.
type capped struct {
	subject string
	left    int
}

// allow records that the egress rules let subject reach the application app.
// The platform is not one application to rely on, and a link of an instance to
// its own application says nothing: neither is kept, nor counted by the cap.
func (x *builder) allow(subject, app, evidence, reason string) {
	if app == "" || app == platformApplication || instanceApplication(subject) == app {
		return
	}
	apps := x.egress[subject]
	if apps == nil {
		apps = map[string]*finding{}
		x.egress[subject] = apps
	}
	f := apps[app]
	if f == nil {
		f = &finding{evidence: map[string]bool{}, reasons: map[string]bool{}}
		apps[app] = f
	}
	f.evidence[evidence] = true
	f.reasons[reason] = true
}

// egressLinks deduces the links of the egress rules and keeps, per subject,
// those to the first applications by name up to the cap. The others are
// counted: a warning of the run, and one log line per subject. The level is
// medium: a rule permits a connection, it does not show one.
func (x *builder) egressLinks() {
	if !x.cfg.linksNetworkPolicies && !x.cfg.linksCilium {
		return
	}
	if x.cfg.linksNetworkPolicies {
		x.networkPolicyEgress()
	}
	if x.cfg.linksCilium {
		x.ciliumEgress()
	}
	subjects := make([]string, 0, len(x.egress))
	for s := range x.egress {
		subjects = append(subjects, s)
	}
	sort.Strings(subjects)
	total := 0
	for _, s := range subjects {
		apps := keys(x.egress[s])
		sort.Strings(apps)
		if n := len(apps) - x.cfg.linksPerSubject; n > 0 {
			apps = apps[:x.cfg.linksPerSubject]
			x.snap.capped = append(x.snap.capped, capped{subject: s, left: n})
			total += n
		}
		for _, app := range apps {
			f := x.egress[s][app]
			for _, evidence := range sortedKeys(f.evidence) {
				for _, reason := range sortedKeys(f.reasons) {
					x.rely(s, app, evidence, "medium", reason)
				}
			}
		}
	}
	if total > 0 {
		x.snap.warnings = append(x.snap.warnings, fmt.Sprintf(
			"egress rules: %d links left out, of %d subjects with more than links_max_per_subject (%d)",
			total, len(x.snap.capped), x.cfg.linksPerSubject))
	}
}

// podSet is the pods a workload makes, known by the labels of its template.
type podSet struct {
	ref, namespace string
	labels         labels.Set
}

// podSets are the pods of every workload that is not a run-once, sorted.
func (x *builder) podSets() []podSet {
	var out []podSet
	add := func(kind, namespace, name string, l map[string]string) {
		out = append(out, podSet{ref: workloadRef(kind, namespace, name), namespace: namespace, labels: l})
	}
	for _, d := range x.snap.deployments {
		add("deployment", d.Namespace, d.Name, d.Spec.Template.Labels)
	}
	for _, s := range x.snap.statefulsets {
		add("statefulset", s.Namespace, s.Name, s.Spec.Template.Labels)
	}
	for _, d := range x.snap.daemonsets {
		add("daemonset", d.Namespace, d.Name, d.Spec.Template.Labels)
	}
	for _, c := range x.snap.cronjobs {
		add("cronjob", c.Namespace, c.Name, c.Spec.JobTemplate.Spec.Template.Labels)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ref < out[j].ref })
	return out
}

// egressSubjects are what the rules of a policy selecting these pods speak of:
// the instance of each workload, else the workload. The platform's instances
// yield to those of other applications, as for what Argo CD deploys into a
// namespace (ADR 0075).
func (x *builder) egressSubjects(pods []podSet, namespace string, selector labels.Selector) []string {
	var others, platform []string
	for _, p := range pods {
		if p.namespace != namespace || !selector.Matches(p.labels) {
			continue
		}
		s := x.workloadInstance[p.ref]
		if s == "" {
			s = p.ref
		}
		if instanceApplication(s) == platformApplication {
			platform = append(platform, s)
		} else {
			others = append(others, s)
		}
	}
	if len(others) == 0 {
		return platform
	}
	return others
}

// networkPolicyEgress reads the egress rules of the NetworkPolicies that lead
// to another namespace (options.links_network_policies), and looks their
// ipBlocks up in options.links_hosts. Ingress rules, peers of the policy's own
// namespace and rules open to every namespace are not evidence.
func (x *builder) networkPolicyEgress() {
	pods := x.podSets()
	residents := x.residents()
	policies := slices.Clone(x.snap.networkPolicies)
	sort.Slice(policies, func(i, j int) bool {
		if policies[i].Namespace != policies[j].Namespace {
			return policies[i].Namespace < policies[j].Namespace
		}
		return policies[i].Name < policies[j].Name
	})
	for _, p := range policies {
		if len(p.Spec.PolicyTypes) > 0 && !slices.Contains(p.Spec.PolicyTypes, networkingv1.PolicyTypeEgress) {
			continue
		}
		name := p.Namespace + "/" + p.Name
		selector, err := metav1.LabelSelectorAsSelector(&p.Spec.PodSelector)
		if err != nil {
			x.snap.problems.add("networkpolicies %s: %v", name, err)
			continue
		}
		subjects := x.egressSubjects(pods, p.Namespace, selector)
		if len(subjects) == 0 {
			continue
		}
		for _, rule := range p.Spec.Egress {
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					app, to := x.cfg.hosts.cidr(peer.IPBlock.CIDR)
					for _, s := range subjects {
						x.allow(s, app, evidenceNetworkPolicy, "NetworkPolicy "+name+" to "+to)
					}
					continue
				}
				targets, err := x.peerApplications(peer, p.Namespace, pods, residents)
				if err != nil {
					x.snap.problems.add("networkpolicies %s: %v", name, err)
					continue
				}
				for _, t := range targets {
					for _, s := range subjects {
						x.allow(s, t.app, evidenceNetworkPolicy, "NetworkPolicy "+name+" to namespace "+t.namespace)
					}
				}
			}
		}
	}
}

// target is an application a peer reaches, and the namespace it is in there.
type target struct{ app, namespace string }

// peerApplications are the applications a peer of a rule of a policy of the
// namespace own reaches in other namespaces.
func (x *builder) peerApplications(peer networkingv1.NetworkPolicyPeer, own string, pods []podSet, residents map[string][]string) ([]target, error) {
	if peer.NamespaceSelector == nil {
		return nil, nil // pods of the policy's own namespace
	}
	namespaces, err := metav1.LabelSelectorAsSelector(peer.NamespaceSelector)
	if err != nil {
		return nil, err
	}
	all := labels.Everything()
	selected := all
	if peer.PodSelector != nil {
		if selected, err = metav1.LabelSelectorAsSelector(peer.PodSelector); err != nil {
			return nil, err
		}
	}
	// "Everywhere", or "everywhere but there", is a permission, not a
	// dependency. A pod selector narrows it to something.
	if selected.Empty() && onlyExcludes(peer.NamespaceSelector) {
		return nil, nil
	}
	var out []target
	for _, ns := range x.snap.namespaces {
		if ns.Name == own || !namespaces.Matches(namespaceLabels(ns)) {
			continue
		}
		for _, app := range x.applicationsOf(ns.Name, selected, pods, residents) {
			out = append(out, target{app: app, namespace: ns.Name})
		}
	}
	return out, nil
}

// applicationsOf are the applications of the pods selected in a namespace:
// all its instances when nothing narrows the selection, those known only from
// Argo CD included.
func (x *builder) applicationsOf(namespace string, selected labels.Selector, pods []podSet, residents map[string][]string) []string {
	var refs []string
	if selected.Empty() {
		env := x.cfg.environment
		if e, ok := x.nsEnv[namespace]; ok {
			env = e
		}
		refs = residents[slug(env)+"/"+slug(namespace)]
	} else {
		for _, p := range pods {
			if p.namespace == namespace && selected.Matches(p.labels) {
				refs = append(refs, x.workloadInstance[p.ref])
			}
		}
	}
	apps := map[string]bool{}
	for _, ref := range refs {
		if app := instanceApplication(ref); app != "" {
			apps[app] = true
		}
	}
	return sortedKeys(apps)
}

// onlyExcludes reports whether a selector selects by what a namespace is not:
// empty, or made of NotIn and DoesNotExist alone.
func onlyExcludes(s *metav1.LabelSelector) bool {
	if len(s.MatchLabels) > 0 {
		return false
	}
	for _, e := range s.MatchExpressions {
		if op := string(e.Operator); !strings.EqualFold(op, "NotIn") && !strings.EqualFold(op, "DoesNotExist") {
			return false
		}
	}
	return true
}

// namespaceLabels are the labels of a namespace, with the name label every
// API server since 1.21 sets.
func namespaceLabels(ns corev1.Namespace) labels.Set {
	out := labels.Set{corev1.LabelMetadataName: ns.Name}
	for k, v := range ns.Labels {
		out[k] = v
	}
	return out
}
