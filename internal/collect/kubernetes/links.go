package kubernetes

import (
	"sort"
	"strings"

	"github.com/graalsystems/trica/pkg/sdk"
)

// This file deduces the evidence links between applications: relies_on
// relations, which prove a link and move no impact (ADR 0075). Every option
// that finds one goes through rely, so that a pair gets one relation whatever
// the number of findings.

const (
	linkType = "relies_on"
	// The values of the evidence attribute this collector finds (the schema
	// controls the whole set).
	evidenceArgoApplication = "argocd_application"
	evidenceArgoResource    = "argocd_resource"
	evidenceRegistry        = "registry"
	evidenceStorage         = "storage"
	evidenceNetworkPolicy   = "network_policy"
	evidenceFQDNPolicy      = "fqdn_policy"
	evidenceIngress         = "ingress"
)

// dockerHub is the registry of an image reference that names none.
const dockerHub = "docker.io"

// levels orders the values of the level attribute.
var levels = map[string]int{"low": 1, "medium": 2, "high": 3}

// linkPair is an instance and the application it relies on.
type linkPair struct{ from, app string }

// reliance is what was found for one pair. Reasons are sets and carry no
// counter: an unchanged link must not be rewritten.
type reliance struct {
	evidence, reasons map[string]bool
	level             string
}

// rely records that subject, an instance or a workload that belongs to no
// application, relies on application app. A link of
// an instance to its own application says nothing and is dropped.
func (x *builder) rely(subject, app, evidence, level, reason string) {
	if app == "" || instanceApplication(subject) == app {
		return
	}
	p := linkPair{subject, app}
	r := x.reliances[p]
	if r == nil {
		r = &reliance{evidence: map[string]bool{}, reasons: map[string]bool{}}
		x.reliances[p] = r
	}
	r.evidence[evidence] = true
	r.reasons[reason] = true
	if levels[level] > levels[r.level] {
		r.level = level
	}
}

// relations emits one relies_on per pair, sorted, with the application it
// points to.
func (x *builder) relations() {
	pairs := make([]linkPair, 0, len(x.reliances))
	for p := range x.reliances {
		pairs = append(pairs, p)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].from != pairs[j].from {
			return pairs[i].from < pairs[j].from
		}
		return pairs[i].app < pairs[j].app
	})
	for _, p := range pairs {
		r := x.reliances[p]
		ref := x.appRef(p.app)
		x.b.Object(ref, "application").Identify("name", p.app)
		rel := x.b.Relate(linkType, p.from, ref).
			With("evidence", sortedKeys(r.evidence)).
			With("reasons", sortedKeys(r.reasons)).
			With("level", r.level)
		rel.Confidence = sdk.Deduced
	}
}

// instanceApplication is the application in an instance ref,
// "instance/<application>/<component>/<environment>/<location>", empty for
// any other ref (a workload's second part is its namespace).
func instanceApplication(ref string) string {
	parts := strings.Split(ref, "/")
	if len(parts) < 2 || parts[0] != "instance" {
		return ""
	}
	return parts[1]
}

// argoLinks deduces what Argo CD already says (options.links_argocd and
// links_argocd_resources): the instance of an Application is deployed by Argo
// CD, and relies on the applications behind the kinds of resources it
// deploys. It runs once every instance exists.
func (x *builder) argoLinks() {
	if x.cfg.linksArgocd == "" && len(x.cfg.linksArgocdResources) == 0 {
		return
	}
	residents := x.residents()
	names := make([]string, 0, len(x.argo))
	for n := range x.argo {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		e := x.argo[n]
		by := "Argo CD Application " + n
		if app := x.cfg.linksArgocd; app != "" {
			for _, s := range x.subjects(e, e.app.namespace, residents) {
				x.rely(s, app, evidenceArgoApplication, "high", by)
			}
		}
		for _, r := range e.app.resources {
			app, ok := x.cfg.linksArgocdResources[r.key]
			if !ok {
				continue
			}
			for _, s := range x.subjects(e, r.namespace, residents) {
				x.rely(s, app, evidenceArgoResource, "high", r.key+" in "+by)
			}
		}
	}
}

// residents indexes the instances of the batch that are not the platform's by
// "environment/namespace".
func (x *builder) residents() map[string][]string {
	out := map[string][]string{}
	for _, ref := range sortedKeys(x.instances) {
		parts := strings.Split(ref, "/")
		if len(parts) == 5 && parts[1] != platformApplication {
			where := parts[3] + "/" + parts[4]
			out[where] = append(out[where], ref)
		}
	}
	return out
}

// subjects are the instances the evidence of an Application, about one
// namespace, speaks of. That is the Application's own instance, but for an
// Application filed under the platform that deploys into a namespace of other
// applications (what provisions a tenant: its secrets, its policies): the
// evidence is then about their instances there, not about the platform. The
// namespaces of platform_namespaces are the platform's own.
func (x *builder) subjects(e argoEntry, namespace string, residents map[string][]string) []string {
	own := []string{e.instance}
	if !e.pl.platform || namespace == "" || x.cfg.platformNS[namespace] {
		return own
	}
	envs := []string{e.pl.environment}
	// A labelled namespace of this cluster puts its workloads in another
	// environment than the cluster's.
	if other := x.nsEnv[namespace]; other != "" && other != e.pl.environment && isLocal(e.app, x.cfg.endpoint) {
		envs = append(envs, other)
	}
	var out []string
	for _, env := range envs {
		out = append(out, residents[slug(env)+"/"+slug(namespace)]...)
	}
	if len(out) == 0 {
		return own
	}
	return out
}

// registryLinks deduces that an instance relies on whoever serves the
// registries of the images it runs (options.links_registries). Only the image
// references are read, which the workload already reports.
func (x *builder) registryLinks(instance string, images []string) {
	for _, img := range images {
		host := imageRegistry(img)
		if app, ok := x.cfg.linksRegistries[host]; ok {
			x.rely(instance, app, evidenceRegistry, "high", "image from "+host)
		}
	}
}

// registryKey normalises a host written in options.links_registries.
func registryKey(host string) string { return strings.ToLower(strings.TrimSpace(host)) }

// imageRegistry is the registry host of an image reference, lower case: its
// first path segment when that is a host (it holds a dot or a port, or is
// localhost), else Docker Hub.
func imageRegistry(ref string) string {
	host, _, path := strings.Cut(ref, "/")
	if path && (strings.ContainsAny(host, ".:") || strings.EqualFold(host, "localhost")) {
		return strings.ToLower(host)
	}
	return dockerHub
}

// resourceKey names a kind of resource as options.links_argocd_resources
// does: "Kind.group", the kind alone for the core group.
func resourceKey(group, kind string) string {
	if group == "" {
		return kind
	}
	return kind + "." + group
}
