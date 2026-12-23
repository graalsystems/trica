# ADR-0075: Evidence links between applications

- **Status**: accepted (2026-12)
- **Concerns**: `internal/schema` (`builtin.yaml`, list values), `internal/graph`, MCP `network_path`
- **Amends**: [ADR 0011](0011-impact.md)

## Context

Nothing says that one application uses another unless a person declares it (`depends_on`,
`calls`, ADR 0071). The platform shows a lot of it: what a deployment tool deploys, the registry
an image comes from, the storage a volume sits on. Recording it as `depends_on` or `calls` would
move impact with nobody having decided it, because the impact mode belongs to the relation type:
neither a confidence nor an attribute can stop such a row from propagating. There is also one
current row per (type, from, to): a deduced claim on the key a person declared would replace
theirs.

## Decision

1. **A relation type of its own, `relies_on`, with no impact mode.** From an application, a
   component, a component instance or a workload, to an application, a component, a component
   instance or an endpoint. Its description says: evidence, no impact. It never shares a key
   with `depends_on` or `calls`, so both rows stand side by side.
2. **Promotion is a declaration.** A link counts in impact only once a person declares
   `depends_on` (takes down) or `calls` (degrades). There is no proposal queue and no new
   discrepancy kind.
3. **Attributes.** `evidence` is a list whose values the schema controls:
   `argocd_application`, `argocd_resource`, `registry`, `storage`, `ingress`,
   `network_policy`, `fqdn_policy`. All are declared at once. `reasons` is a free list, without
   counters. `level` is `high`, `medium` or `low`.
4. **List values are checked.** An attribute of kind `list` may give `values`: each entry must be
   one of them (compared and stored in lower case), and the list is stored as a sorted set. A
   list without `values` is unchanged. This also applies to custom list attributes that give
   `values`, which were ignored until now.
5. **Merge rule.** A batch holds one relation per (type, from, to), the last one winning, so a
   producer merges what it found for a pair before emitting it: the union of the evidence, the
   union of the reasons, the strongest level. It sorts `reasons` and drops their duplicates, so
   that an unchanged link is not rewritten.
6. **`network_path` does not follow `relies_on`** unless `relation_types` names it: links to a
   shared tool would put any two instances two hops apart. Every other relation is still
   followed by default.

## What the `kubernetes` collector deduces

Each source is an option of the target, off by default. One assembler merges what all of them
find, per pair (rule 5).

| Option | Read | Evidence |
|---|---|---|
| `links_argocd` | the Argo CD Applications, already listed | `argocd_application` |
| `links_argocd_resources` | the group, kind and namespace in their `status.resources` | `argocd_resource` |
| `links_registries` | the image references the workloads already report | `registry` |
| `links_storage` | PersistentVolumeClaims and StorageClasses (and the claim names of pods and templates) | `storage` |
| `links_ingress` | the Ingresses, and with `endpoints_nginx` the VirtualServers | `ingress` |
| `links_network_policies` | the egress rules of NetworkPolicies | `network_policy` |
| `links_cilium`, `links_hosts` | the `toFQDNs`, `toCIDR` and `toCIDRSet` of CiliumNetworkPolicies | `fqdn_policy` |

Whose evidence it is. For an image, the instance running the workload; a workload of no application has
no link. For Argo CD, the subject is the instance made from the Application. One exception: an
Application filed under `platform` that deploys into a namespace where other applications have
instances (the secrets and policies of a tenant) speaks of those instances, not of the platform.
With several applications in the namespace, each gets the link: nothing says which one consumes
the resource, and evidence that is never promoted costs a review line, not a wrong impact. With
none, or in a namespace of `platform_namespaces`, the Application's own instance keeps it.

Storage (`links_storage`, level `high`: a volume on a class is a runtime fact). The operator maps
a StorageClass or a provisioner to the application that serves it: nothing in the cluster says which
workloads run a CSI driver. The class name wins over the provisioner. The subject is the instance of
the workload that mounts the claim, else the workload. It needs a new
right, two list rules, which the chart grants only with `collect.kubernetes.rbac.storage`. Never a
Secret nor a ConfigMap; of a volume, only its claim name.

Ingress (`links_ingress`, level `high`: the controller serves the host at run time). The subject is
each instance an endpoint exposes. `endpoints_nginx` adds VirtualServers as a source of endpoints:
host and upstream services only, an absent CRD is not a failure, and the chart grants the list only
with `collect.kubernetes.rbac.nginx`. TransportServers are left out (their endpoint would not be
`https://`, and a wrong strong identity is re-keyed later) and so are VirtualServerRoutes.

Egress rules (`links_network_policies`, level `medium`: a rule permits a connection, it does not
show one). Only what leads from one namespace to another counts. The subjects are the pods the
policy selects, so the evidence is never about whoever deployed the policy: what the platform
provisions in a tenant namespace speaks of the tenant's pods. Each workload selected is a subject
(its instance, else itself), and the platform's instances yield to the others of the same
selection. The targets are the applications of the pods the peer selects, never `platform`, which
is not one thing. Ignored: ingress rules (what may arrive says nothing of who calls), the policy's
own namespace, a rule with no peer, and a namespace selector that is empty or
only excludes (`NotIn`, `DoesNotExist`) without a pod selector: "everywhere" is a permission, not
a dependency. `links_max_per_subject` (20) bounds the applications one subject is linked to by
egress rules: the first by name are kept, the others are counted in a warning and logged per
subject. The list of NetworkPolicies needs `collect.kubernetes.rbac.networkPolicies`.

Names and addresses (`links_hosts`, level `medium`). Nothing in a cluster says which application
answers at an outside name, so the operator does, and the table is read for the egress rules of
CiliumNetworkPolicies (`links_cilium`, evidence `fqdn_policy`) and for the `ipBlock` peers of
NetworkPolicies (evidence `network_policy`: the rule is one). Two rules keep a permission from
becoming an invented dependency. A pattern is never expanded: a `matchPattern` matches only the
entry written the same way, because `*.example.test` permits every name under it and linking to
each listed one would link to applications the workload may never call; who wants the link states
the pattern in the table, and so says what it means. A range matches only an entry that holds all
of it, the narrowest one winning: a rule for one address of an application's network is about that
application, a rule wider than the entry also opens other things. Entries for every address are
refused. `CiliumClusterwideNetworkPolicy`, `egressDeny`, `toEntities`, `toEndpoints`,
`toServices` and CIDR groups are not read; `except` blocks are not subtracted. The list needs
`collect.kubernetes.rbac.cilium`; a cluster without the CRD is healthy. The cap of egress links is
shared.

## Consequences

- Attributes are not merged across sources: the winning claim holds the whole row (priority
  rule, then confidence, then recency), so a pair seen by two sources shows one source's
  evidence. The others stay in `rel_claims`. Changing this is an engine change.
- A batch holding `relies_on` needs a server that knows the type: upgrade the server before the
  collectors.
- No migration: built-in types live in the registry.
