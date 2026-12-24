package kubernetes

import (
	"fmt"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// virtualServerResource is the NGINX Ingress Controller's VirtualServer,
// listed when the target asks for it. TransportServers and
// VirtualServerRoutes are not read.
var virtualServerResource = schema.GroupVersionResource{Group: "k8s.nginx.org", Version: "v1", Resource: "virtualservers"}

// virtualServers makes the endpoints of the hosts the VirtualServers serve
// (options.endpoints_nginx), as servicesAndIngresses does for Ingresses. Of a
// VirtualServer only the host and the services of its upstreams are read. A
// malformed one is a problem of the run.
func (x *builder) virtualServers() {
	list := x.snap.virtualServers
	sort.Slice(list, func(i, j int) bool {
		if list[i].GetNamespace() != list[j].GetNamespace() {
			return list[i].GetNamespace() < list[j].GetNamespace()
		}
		return list[i].GetName() < list[j].GetName()
	})
	for i := range list {
		u := &list[i]
		rules, err := virtualServerRules(u)
		if err != nil {
			x.snap.problems.add("virtualservers.k8s.nginx.org %s/%s: %v", u.GetNamespace(), u.GetName(), err)
			continue
		}
		x.endpoints(u.GetNamespace(), rules, "VirtualServer "+u.GetNamespace()+"/"+u.GetName())
	}
}

// virtualServerRules is one rule, host and service, per upstream of a
// VirtualServer. It is a custom resource: any field may have the wrong type.
func virtualServerRules(u *unstructured.Unstructured) ([]map[string]any, error) {
	host, _, err := unstructured.NestedString(u.Object, "spec", "host")
	if err != nil {
		return nil, fmt.Errorf("spec.host: %w", err)
	}
	upstreams, _, err := unstructured.NestedSlice(u.Object, "spec", "upstreams")
	if err != nil {
		return nil, fmt.Errorf("spec.upstreams: %w", err)
	}
	var rules []map[string]any
	for i, up := range upstreams {
		m, ok := up.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("spec.upstreams[%d]: not an object", i)
		}
		svc, _ := m["service"].(string)
		rules = append(rules, map[string]any{"host": strings.TrimSpace(host), "service": svc})
	}
	return rules, nil
}
