# Kubernetes collector

Kind: `kubernetes`. Source name: `kubernetes:<target name>`.

Reads one Kubernetes cluster through its API: nodes, namespaces, workloads,
pods, services, ingresses and, when KubeVirt is installed, its virtual machine
instances, and the applications and environments they run (ADR 0069). It is read-only: it only issues `list` calls (and one `GET
/version`), it never reads a Secret or a ConfigMap, and the ServiceAccount it
runs with has no verb but `get`, `list` and `watch`.

One run lists everything once (paged, 500 objects per call) and emits one batch
with full scope. Following the cluster in real time with informers (watch) is a
follow-up, see "What is not collected".

## Configuration

```yaml
targets:
  # Inside the cluster: the pod's ServiceAccount is the credential.
  - kind: kubernetes
    name: prod
    options:
      cluster: prod
      finished_pods: false # the default: pods that have ended are not collected

  # From outside: a kubeconfig.
  - kind: kubernetes
    name: lab
    address: https://192.0.2.10:6443      # optional, overrides the kubeconfig's server
    password: file:/run/secrets/lab-token # optional bearer token, overrides the kubeconfig's
    tls: {ca_file: /etc/trica/lab-ca.crt}
    options:
      cluster: lab
      kubeconfig: /etc/trica/lab.kubeconfig
      context: lab-readonly

  # From outside, without a kubeconfig: the API server URL, a ServiceAccount
  # token and the CA of the cluster are all the target needs.
  - kind: kubernetes
    name: edge
    address: https://192.0.2.20:6443
    password: file:/run/secrets/edge-token
    tls: {ca_file: /etc/trica/edge-ca.crt}
    options:
      cluster: edge
```

| Where | Setting | Meaning |
|---|---|---|
| `address` | empty or `in-cluster` | In-cluster configuration (ServiceAccount token and the `KUBERNETES_SERVICE_*` variables). |
| `address` | an `https://` URL, without `options.kubeconfig` | The API server itself: `password` (its bearer token) is then required, and `tls.ca_file` names the CA that signed its certificate (without it the system's roots are used, right for a managed cluster with a public certificate). `http://` is refused: the token would travel in clear. |
| `address` | anything else | Needs `options.kubeconfig`. A value with `://` overrides the server of the kubeconfig's context (a tunnel, a load balancer); any other value is just a label. |
| `options.cluster` | required | Name of the cluster: the identity of the `k8s_cluster` object and the scope of everything below it. Two clusters need two names, or their objects merge. |
| `options.kubeconfig` | path | Kubeconfig file. Not needed in-cluster, nor for an `https://` address with a `password`. |
| `options.context` | name | Context of the kubeconfig; empty is its current context. Refused without `options.kubeconfig`. |
| `options.finished_pods` | bool, default `false` | Also collects the pods that have ended (phase `Succeeded` or `Failed`). Off by default: on a cluster running CI or batch jobs they outnumber the live pods by far (on one cluster, 2 000 finished Tekton pods out of 2 363 made `pods -A` a 118 MB answer that outlasted the 30 s timeout), and they run nothing. |
| `password` | secret reference | Optional bearer token (`file:` or `env:`), overrides the kubeconfig's credentials. Never read from the cluster. |
| `tls.ca_file` | path | CA that signed the API server's certificate. |
| `tls.insecure` | bool | Skips verification (and ignores the CA). Explicit, per target. `tls.min_version` is not applied: client-go negotiates its own. |
| `options.environment` | name, default `options.cluster` | The environment this cluster is: its `environment` object, `k8s_cluster deployed_in` it. A namespace labelled `trica.io/environment=<x>` is `deployed_in` `<x>` instead, and its instances too. |
| `options.environment_kind` | `prod`, `staging`, `dev`, `test`, `build`, `other` | Kind of the environment; guessed from the name when empty (`prod`, `dev`, `staging`, `test`, `build` and their usual spellings). |
| `options.argocd` | bool, default `false` | Also lists `applications.argoproj.io` in `argocd_namespace` (read-only). Set it on the collector of the cluster that runs Argo CD. |
| `options.argocd_namespace` | name, default `argocd` | Where the Applications live. |
| `options.argocd_clusters` | map server or name to environment | The environment of an Application's destination: `{"https://203.0.113.1:6443": dev}`. In-cluster destinations are this cluster. An unmapped one is named after its host and reported as a warning. Never read from Argo CD's cluster Secrets (they hold tokens). |
| `options.argocd_project_prefix` | text, default `tenant-` | A project `<prefix><x>` deploys the application `<x>`. Empty: no prefix, every project but `default` is read as `<x>` with its suffix removed. |
| `options.argocd_project_suffixes` | list, default `-ci` | The first listed suffix the project name ends with is removed, once (`tenant-<x>-ci` deploys `<x>`). `[]` removes nothing. |
| `options.argocd_platform_projects` | list of Argo CD projects | Applications of these projects are all components of the application `platform`. An Application that carries `trica.io/application` is that application instead, and so are its workloads, whatever their `part-of` label. |
| `options.platform_applications` | map Application name to application | Platform tools that are applications of their own. See [Platform tools as applications](#platform-tools-as-applications). |
| `options.namespace_applications` | map namespace to application | Tools nothing labels. See [Namespaces as applications](#namespaces-as-applications). |
| `options.links_argocd` | application | The application Argo CD is: the instance of every Application gets an evidence link to it. See [Evidence links](#evidence-links). Off by default. |
| `options.links_argocd_resources` | map `Kind.group` to application | Who serves a kind of resource Argo CD deploys. See [Evidence links](#evidence-links). Empty by default. |
| `options.links_registries` | map registry host to application | Who serves a registry: the instances running its images get an evidence link to it. See [Evidence links](#evidence-links). Empty by default. |
| `options.links_storage` | map StorageClass or provisioner to application | Who serves the storage of a volume claim. See [Storage links](#storage-links). Empty by default. |
| `options.links_network_policies` | `false` | Links from the egress rules of NetworkPolicies. See [NetworkPolicy links](#networkpolicy-links). |
| `options.links_max_per_subject` | `20` | Most applications the egress rules may link one subject to. |
| `options.links_cilium` | `false` | Links from the FQDNs and CIDRs of CiliumNetworkPolicies. See [Names and addresses](#names-and-addresses-cilium-and-links_hosts). |
| `options.links_hosts` | map name, pattern, address or CIDR to application | Who answers there. See [Names and addresses](#names-and-addresses-cilium-and-links_hosts). Empty by default. |
| `options.endpoints_nginx` | `false` | Also make endpoints from nginx VirtualServers. See [NGINX VirtualServers and ingress links](#nginx-virtualservers-and-ingress-links). |
| `options.links_ingress` | application | The application the ingress controller is. See [NGINX VirtualServers and ingress links](#nginx-virtualservers-and-ingress-links). Off by default. |
| `options.platform_namespaces` | list of namespaces | A workload labelled `app.kubernetes.io/part-of` in one of them (the platform's tools installed outside Argo CD: `kube-system`, `argocd`...) is the component `<part-of>` of the application `platform`, not an application of its own. |
| `timeout` | duration | Bounds the whole run (default 30 s), and each request. |

Exec-based and auth-provider credentials of a kubeconfig work as client-go
supports them; prefer a static ServiceAccount token for a collector.

### Storage links

`links_storage` turns the volume claims of a cluster into `relies_on` relations (evidence
`storage`, level `high`, no impact): claim, its StorageClass, the class's provisioner (the CSI
driver), and the application that serves it.

```yaml
options:
  links_storage:
    rbd.csi.example.com: block-storage   # a provisioner: every class it serves
    scratch: local-storage               # a class name, which wins over the provisioner
```

- The keys are exact names. A claim whose class and provisioner are both unlisted, or that has no
  class, makes no link. A listed class that no longer exists is still found by its name.
- The claims of a workload are those its pods and its template mount, and those a StatefulSet's
  claim templates made (even scaled to zero). The subject is the workload's instance, else the
  workload itself. Jobs that no CronJob started are left out; so are pods no known controller owns,
  generic ephemeral volumes and claims nothing mounts.
- It lists `persistentvolumeclaims` and `storageclasses`, which the chart grants only with
  `collect.kubernetes.rbac.storage` (a cluster role rule each; `remoteCollector.kubernetes.rbac.storage`
  for a remote collector). A refused list makes the run partial.
- Nothing else of a volume is read: no Secret, no ConfigMap, no volume content.

### NGINX VirtualServers and ingress links

With `endpoints_nginx`, the VirtualServers (`k8s.nginx.org/v1`) are listed too: the host of one
whose upstream services send traffic to the pods of an instance is an endpoint `https://<host>`
that exposes it, as an Ingress host is. A cluster without the CRD has none (one log line, not a
failure); a refused list makes the run partial.

With `links_ingress` (the application the ingress controller is), every instance exposed by an
endpoint read from an Ingress or a VirtualServer gets a `relies_on` link to it: evidence
`ingress`, level `high`, one reason per `Ingress <ns>/<name>` or `VirtualServer <ns>/<name>`. It
moves no impact. A cluster with several ingress controllers gets the one application named.

```yaml
options:
  endpoints_nginx: true
  links_ingress: ingress-nginx
```

Read of a VirtualServer: `spec.host` and the service of each of `spec.upstreams`, nothing else
(no snippet, TLS secret name or policy). Not read: TransportServers (no recorded shape, and an
`https://` endpoint would be wrong for a TCP one) and VirtualServerRoutes, so a VirtualServer whose
upstreams all live in routes gives no endpoint. The chart grants the list only with
`collect.kubernetes.rbac.nginx` (`remoteCollector.kubernetes.rbac.nginx` for a remote collector).

### NetworkPolicy links

`links_network_policies` reads the **egress** rules of the NetworkPolicies that lead from one
namespace to another: an instance whose pods may reach the pods of another application gets a
`relies_on` link to it (evidence `network_policy`, level `medium`, no impact), with one reason per
`NetworkPolicy <ns>/<name> to namespace <ns>`.

```yaml
options:
  links_network_policies: true
  links_max_per_subject: 20
```

- Subjects: the workloads whose pod template the policy's `podSelector` matches, each as its
  instance, else itself. The platform's instances yield to the others of the same selection.
  Jobs that no CronJob started are left out.
- Targets: in the namespaces the peer's `namespaceSelector` matches, the applications of the pods
  its `podSelector` matches; with no pod selector, of every instance there, those known only from
  Argo CD included. Never `platform`.
- An `ipBlock` peer is looked up in `links_hosts` (below), and says nothing without it.
- Ignored: ingress rules, the policy's own namespace, a rule with no peer, and a
  namespace selector that is empty or only excludes (`NotIn`, `DoesNotExist`) without a pod
  selector. Ports are not read: a rule that only opens DNS to an application links to it.
- Over `links_max_per_subject`, the applications first by name are kept; the run carries a warning
  with the count and logs each subject cut.
- It lists `networkpolicies`, which the chart grants only with
  `collect.kubernetes.rbac.networkPolicies` (`remoteCollector.kubernetes.rbac.networkPolicies` for a
  remote collector). A refused list makes the run partial. Policies of
  other kinds (Calico, Cilium) are not read.

### Names and addresses (Cilium and links_hosts)

`links_cilium` lists the CiliumNetworkPolicies and looks up what their **egress** rules name
(`toFQDNs`, `toCIDR`, `toCIDRSet`) in `links_hosts`, the table saying which application answers
there: `relies_on`, evidence `fqdn_policy`, level `medium`, no impact, one reason per
`CiliumNetworkPolicy <ns>/<name> to <name|pattern|CIDR>`. The `ipBlock` peers of
`links_network_policies` are looked up in the same table (evidence `network_policy`).

```yaml
options:
  links_cilium: true
  links_hosts:
    mail.example.test: mail
    "*.objects.example.test": object-storage   # only for a rule with this very pattern
    198.51.100.0/24: ledger
```

- A name (`matchName`) matches the same name, case and final dot apart.
- A pattern (`matchPattern`) matches only an entry written the same way. It is not expanded to the
  listed names it covers: a permission for a family of names does not show which are used.
- A CIDR of a rule matches the narrowest entry that holds all of it; an address is a /32 or /128.
  A range wider than an entry matches nothing through it, and an entry for every address is refused.
- The subjects are those of the NetworkPolicy links, selected by `endpointSelector` (`spec` and
  `specs`; the `k8s:` and `any:` prefixes and the namespace label are understood, other sources of
  labels select nothing). The cap `links_max_per_subject` is shared.
- Not read: CiliumClusterwideNetworkPolicies, `egressDeny`, `toEntities`, `toEndpoints`,
  `toServices`, CIDR groups, ports. `except` blocks are not subtracted.
- It lists `ciliumnetworkpolicies`, which the chart grants only with
  `collect.kubernetes.rbac.cilium` (`remoteCollector.kubernetes.rbac.cilium` for a remote
  collector). A cluster without the CRD is not a failure (one log line); a
  refused list makes the run partial.

## What is collected

| Kubernetes | trica | Attributes and relations |
|---|---|---|
| server version (`/version`) | `k8s_cluster` | `name` (identity, from `options.cluster`), `version` (gitVersion), `distribution` (guessed from the version suffix: `+k3s`, `+rke2`, `+k0s`, `-eks-`, `-gke.`, otherwise `kubernetes`), `api_endpoint` |
| `Node` | `k8s_node` in the cluster | identity `name`, `uid`; `system_uuid`, `kubelet_version`, `os_image`, `kernel`, `roles` (from `node-role.kubernetes.io/*` labels), `ready` (Ready condition), `internal_ip`, `cpu_capacity` and `memory_capacity_bytes` (from `status.allocatable`), `unschedulable` (cordoned: `spec.unschedulable`). Relation `hosts` from the `device` whose `hw_uuid` equals `system_uuid` (found by the server; unresolved while no device has it). |
| `Namespace` | `namespace` in the cluster | identity `name`, `uid`; `labels` |
| `Deployment`, `StatefulSet`, `DaemonSet`, `CronJob`, `Job` | `workload` in its namespace | identity `name`, `uid`; `kind`, `replicas` and `ready_replicas` (not for cron jobs and jobs), `images` (pod template containers). A Job whose controller is a CronJob of the snapshot is **not** a workload: its pods are `served_by` the CronJob (one object per CronJob, not one per run, ADR 0070 point 4). A Job without a known CronJob stays a `job` workload. |
| `ReplicaSet` | nothing | Only used to attach a pod to its Deployment. |
| `Pod` (live ones; all with `finished_pods`) | `pod` in its namespace | identity `name`, `uid`; `phase`, `pod_ip`, `node_name`, `restarts` (sum over containers), `images`, `cpu_request` and `memory_request_bytes` (what the scheduler places the pod by: per resource the larger of the sum over the containers and the largest init container; pod overhead is not added; 0 for a pod without requests). Relations: `hosts` node -> pod; `served_by` workload -> pod (through the ReplicaSet for a Deployment, through the Job for a CronJob). Pods owned by a Node (static pods), by a KubeVirt instance (virt-launcher) or by nothing have no workload. |
| `Service` | `k8s_service` in its namespace | identity `name`, `uid`; `type`, `cluster_ip` (`None` for headless), `ports` (name, port, protocol, target port, node port), `selector`. Relations: `served_by` service -> pod (pods of the same namespace matching the selector, not finished); `exposed_by` workload -> service (workloads owning those pods). A service without selector has no relation. |
| `Ingress` | `ingress` in its namespace | identity `name`, `uid`; `hosts`; `rules` (one entry per host and path: host, path, path type, backend service, port). Relation `exposed_by` service -> ingress for each backend service. |
| KubeVirt `VirtualMachineInstance` | `vm` | identity `uuid` (firmware UUID, else the instance UID) and `name`; `namespace`, `vcpus` (cores x sockets x threads, when the instance declares a cpu block), `memory_bytes` (guest memory, else the pod's memory request or limit), `power_state` (Running -> running, Paused condition -> paused, Succeeded/Failed -> stopped, otherwise unknown), `os_name` (guest agent). Relation `hosts` node -> vm. |
| VMI `status.interfaces` | `interface` in the `vm` | `name`, `kind: virtual`, `mac`; each address (loopback and link-local are dropped) is an `ip_address` `assigned_to` the interface. |

| `app.kubernetes.io/part-of`, `name`, `component`, `version` of a workload | `application`, `component` (in it), `component_instance` (in the component) | Instance key `application/component/environment/namespace`; `runs_on` the workload; `deployed_in` the environment; `version` from the label, else the image tag. No label, no application, unless `namespace_applications` lists the namespace. In a namespace of `platform_namespaces`, the application is `platform` and the component the `part-of` value. |
| Ingress host serving a service of an instance | `endpoint` | `url` `https://<host>`, `exposed_by` the instance. |
| Argo CD `Application` (with `argocd`) | `component_instance` | Same key rule, in the environment of the destination cluster; `health`, `sync_status`, `version` (`targetRevision@sha7`, only if no label gave one); `repository` of the application (credentials stripped). See below. |
| Its `status.resources` (Deployments, StatefulSets, DaemonSets, CronJobs), for a destination that is not this cluster | `k8s_cluster` (named after the environment, `api_endpoint` the destination), `namespace`, `workload` (`kind`) | `runs_on` instance -> workload; `deployed_in` cluster -> environment. No pods, nodes or replica counts: an Application does not carry them. A collector running on that cluster later meets these objects by name. |

Lists are sorted, so two runs on an unchanged cluster emit the same batch.

Pods that have ended are left out by the API server itself (field selector
`status.phase!=Succeeded,status.phase!=Failed`, applied before paging), and
again on the way back in case a server ignores the selector. A pod that ends
between two runs is not seen by the second one and becomes `absent`, like any
object a full-scope run no longer sees; its CronJob (or standalone Job) keeps its own object.

### Applications and Argo CD

Application name, in order: `trica.io/application` (annotation or label of the
Application); a platform project (`platform`); `app.kubernetes.io/part-of`; the
project naming convention, `tenant-<x>` by default with `-ci` dropped
(`argocd_project_prefix`, `argocd_project_suffixes`); any other named project but `default`; the
Application's name without its environment suffix. Component: `trica.io/component`, else the name without the
application prefix and the suffix. The same instance seen by workload labels
(here or from another cluster's collector) and by Argo CD has the same key, so
the server keeps one object. A multi-source Application is read through the
source that has a path or a chart, with the matching synced revision. An
Application that does not parse is a problem (partial scope); a failed or
forbidden list of Applications is a problem too; a destination no option maps
is only a warning. Without `argocd`, a workload with only an Argo CD label gets
no application unless it also has a component label (Application named
`<application>-<component>-<env>`).

### Platform tools as applications

`argocd_platform_projects` files every Application of those projects under `platform`.
`platform_applications` takes some of them out:

```yaml
options:
  argocd: true
  argocd_platform_projects: [infra]
  platform_applications:
    registry: registry           # Applications registry-build, registry-prod...
    registry-config: registry    # two Applications, one application
    storage-driver: storage-driver
```

A key is the exact name of an Argo CD Application without its environment suffix (no wildcard,
no prefix match); the value is the application. The component is `trica.io/component`, else what
the usual rule gives (the name without the application prefix). A workload of a listed tool
keeps its `component` label as its component, whatever its `part-of` label or namespace says,
and keeps the same identity when the list of Applications fails or `argocd` is off: the name in
its `argocd.argoproj.io/instance` label is looked up in the same table (set it on the
collectors of the other clusters too). Set the component on the workload, not only with
`trica.io/component` on the Application, which is unknown when Applications are not read.
`trica.io/application` on an Application wins over the table, but only while it can be read.

Listing a tool changes the identity of its instances (`platform/<component>/...` to
`<application>/<component>/...`): the old objects become `absent`, new ones appear.

### Namespaces as applications

Some tools carry no label and are deployed by no Argo CD Application (a certificate manager or
an ingress controller installed by hand, the DNS server of the cluster...), so they belong to no
application. `namespace_applications` names what the workloads of a namespace are:

```yaml
options:
  namespace_applications:
    cert-manager: cert-manager                 # one component per workload
    ingress: ingress-controller/controller     # everything is this one component
```

A key is the exact name of a namespace (no wildcard); the value is `application` or
`application/component`. Without a component in the entry, it is the workload's
`app.kubernetes.io/name` label (else its name) without the application prefix.

This is the last rule: a workload filed by any other one (a `part-of` label, an Argo CD
Application, `platform_applications`...) is not affected, so listing a namespace that also holds
a tenant's workloads does not change their identity. A workload with an
`argocd.argoproj.io/instance` label is never filed by its namespace, whether its Application is
read or not: it would otherwise change identity with a failed list. Jobs are never instances.

A workload filed this way gets a new instance; if it later gains a label that files it
elsewhere, the old object becomes `absent`.

### Evidence links

These options turn what is already read into `relies_on` relations from a component instance to
an application. They are evidence and move no impact (ADR 0075): declare `depends_on` or `calls`
to make a link count. All are off by default and add no request. The two Argo CD ones need
`argocd`.

```yaml
options:
  argocd: true
  links_argocd: argo-cd
  links_argocd_resources:
    Certificate.cert-manager.io: certificates
    InfisicalSecret.secrets.infisical.com: vault
  links_registries:
    registry.example.test: registry
```

| Option | Finds | `evidence` | `reasons` |
|---|---|---|---|
| `links_argocd` | every Application's instance | `argocd_application` | `Argo CD Application <name>` |
| `links_argocd_resources` | each mapped kind in `status.resources` | `argocd_resource` | `<Kind.group> in Argo CD Application <name>` |
| `links_registries` | each mapped registry host among the images of a workload's instance | `registry` | `image from <host>` |

- A key of `links_argocd_resources` is the exact `Kind.group`, the kind alone for the core group
  (`Secret`).
- A key of `links_registries` is the exact host of the image references, with the port they
  carry, case ignored; `docker.io` for a reference that names none. Only the images of the pod
  template's containers are read, not those of init containers. The subject is the instance
  running the workload: a workload of no application, and a job, have no link.
- A pair gets one relation: the union of what was found, sorted, without counters, `level` the
  strongest (`high` here). Every relation is `deduced`.
- The subject is the Application's instance. But an Application filed under the platform that
  deploys into a namespace where other applications have instances (what provisions a tenant)
  speaks of those instances, all of them; a resource is placed by its own namespace, a
  cluster-scoped one by the Application's destination. It stays the Application's own instance
  when the namespace holds no other application, or is one of `platform_namespaces`. Only the
  instances this collector sees count: those of its cluster's workloads and of the Applications.
- A link of an instance to its own application is dropped. The target application is created
  when nothing else reports it, so check the spelling.

### Caveats

- **Pod and service addresses are not collected as `ip_address`**: pod and
  service networks overlap between clusters, and `ip_address` is identified
  by its address alone. Only VM addresses are, because they are the machine's
  own. Two clusters whose VMs share a private address will share the object.
- **The device-to-node link** (`hosts`) relies on the kubelet's `systemUUID`
  (the SMBIOS UUID). Virtual machines cloned from a template can share it. The
  link is only proposed if a device (for example from the BMC or hypervisor
  collectors) carries that `hw_uuid`.
- A pod scheduled on a node missing from the node list (removed while the run
  was reading) has no `hosts` relation: the relation needs both ends.
- `cpu_capacity` and `memory_capacity_bytes` are the node's *allocatable*
  resources (what the scheduler can hand out), not the hardware's.
- The `kubernetes.io/metadata.name` label and the others of a namespace are
  collected as is in `labels`; no other labels or annotations are.

## Errors

| Situation | Result |
|---|---|
| Cannot build the client (missing kubeconfig, unknown context, unreadable token, not in a cluster) | `Failed` batch, `connect: ...` in the health. |
| `/version` fails (unreachable, refused credentials, not an API server, timeout) | `Failed` batch, `server version: ...`. |
| Credentials refused (401) or timeout during the lists, or every list failing | `Failed` batch. |
| One list fails (RBAC forgot a resource: 403, a response that cannot be decoded) | Partial scope: what was read is kept, nothing else is withdrawn, health is not OK and names the failed lists. |
| KubeVirt API absent (404) | Not an error: the cluster has no KubeVirt. |
| Applications forbidden (403), not installed (404), or one malformed | Partial scope, named in the health. |
| An Argo CD destination no `argocd_clusters` entry maps | Warning, once per environment name; scope stays full. |
| One VirtualMachineInstance is malformed | Reported as a warning, that instance is skipped, partial scope. |

A `Failed` or partial batch never has full scope: an unread resource must not
make its objects absent (ADR 0005).

## Role to grant

The collector needs the verbs `get`, `list` and `watch` on the resources below
and nothing else. **It is deliberately not granted Secrets or ConfigMaps**:
nothing it maps lives there, and a collector that cannot read them cannot leak
them.

`endpoints`, `endpointslices` and `virtualmachines` are granted but not read
yet: they are reserved for the follow-up (service endpoints as seen by the
control plane, stopped virtual machines). Remove them if you prefer to grant
only what is read today.

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: trica-collector
  namespace: trica
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: trica-collector
rules:
  - apiGroups: [""]
    resources: [nodes, namespaces, pods, services, endpoints]
    verbs: [get, list, watch]
  - apiGroups: [discovery.k8s.io]
    resources: [endpointslices]
    verbs: [get, list, watch]
  - apiGroups: [apps]
    resources: [deployments, statefulsets, daemonsets, replicasets]
    verbs: [get, list, watch]
  - apiGroups: [batch]
    resources: [jobs, cronjobs]
    verbs: [get, list, watch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses]
    verbs: [get, list, watch]
  - apiGroups: [kubevirt.io]
    resources: [virtualmachineinstances, virtualmachines]
    verbs: [get, list, watch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: trica-collector
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: trica-collector
subjects:
  - kind: ServiceAccount
    name: trica-collector
    namespace: trica
```

With `argocd`, add a namespaced grant in the Argo CD namespace (the chart does
it with `collect.kubernetes.rbac.argocd`); nothing else of Argo CD, and never
its Secrets:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: trica-collector-argocd, namespace: argocd}
rules:
  - apiGroups: [argoproj.io]
    resources: [applications]
    verbs: [get, list, watch]
```

With `links_storage`, add these rules to the cluster role (the chart does it with
`collect.kubernetes.rbac.storage`):

```yaml
  - apiGroups: [""]
    resources: [persistentvolumeclaims]
    verbs: [get, list, watch]
  - apiGroups: [storage.k8s.io]
    resources: [storageclasses]
    verbs: [get, list, watch]
```

With `endpoints_nginx`, add this rule to the cluster role (the chart does it with
`collect.kubernetes.rbac.nginx`):

```yaml
  - apiGroups: [k8s.nginx.org]
    resources: [virtualservers]
    verbs: [get, list, watch]
```

With `links_network_policies`, add this rule to the cluster role (the chart does it with
`collect.kubernetes.rbac.networkPolicies`):

```yaml
  - apiGroups: [networking.k8s.io]
    resources: [networkpolicies]
    verbs: [get, list, watch]
```

With `links_cilium`, add this rule to the cluster role (the chart does it with
`collect.kubernetes.rbac.cilium`):

```yaml
  - apiGroups: [cilium.io]
    resources: [ciliumnetworkpolicies]
    verbs: [get, list, watch]
```

`GET /version` needs no grant (the `system:public-info-viewer` role covers it).
For a collector running outside the cluster, create a token for the
ServiceAccount (`kubectl create token trica-collector -n trica --duration=...`,
or a long-lived token Secret created by the cluster administrator) and
reference it with `password: file:...`; the collector itself never reads that
Secret from the cluster.

## Versions

| Cluster | Status |
|---|---|
| K3s v1.31 with Cilium, KubeVirt 1.4 | Modelled on a synthesised fixture (`testdata/k3s-1.31`), **not tested on a real cluster**. |
| kubeadm v1.29 | Modelled on a synthesised fixture (`testdata/kubeadm-1.29`), **not tested on a real cluster**. |
| Other Kubernetes (RKE2, EKS, GKE, OpenShift, ...) | Untested. Only GA APIs are used (`v1`, `apps/v1`, `batch/v1`, `networking.k8s.io/v1`), which exist since Kubernetes 1.21 (`batch/v1` CronJob). |
| Build cluster with Argo CD v3.3 on k3s v1.31.1 | Recorded 2026-10-26 (`testdata/build-1.31`, `dev-1.31`), anonymised; read through the fake, **not run by trica against the live Argo CD**. |
| KubeVirt | `kubevirt.io/v1` VirtualMachineInstance, as served by KubeVirt 1.x. Untested on a real cluster. |

The client library is `k8s.io/client-go` v0.37, which targets Kubernetes 1.37.
Its supported skew with a server is +-1 minor version; against 1.31 or 1.29 it
is outside that guarantee. The collector only uses list calls on GA APIs, which
the API server keeps serving across versions, and the fixtures model those
servers, but this has not been run against a real 1.29 or 1.31 server.

## What is not collected

| Not collected | Why |
|---|---|
| Secrets, ConfigMaps | A collector that cannot read them cannot leak them; nothing mapped lives there. |
| TLS secrets of an Ingress (the name is not even read) | Same. |
| Init containers, ephemeral containers, container resources and limits | Out of the model so far. |
| Services: endpoints, EndpointSlices | Selector matching is used instead; reserved for the follow-up. |
| Ingress controller addresses (`status.loadBalancer`), IngressClass, Gateway API | Follow-up. |
| Stopped `VirtualMachine` resources | Only running instances are observed; reserved for the follow-up. |
| PersistentVolumes and claims, StorageClasses, CRDs other than KubeVirt | Out of the model so far. |
| Pod and service IPs as `ip_address` | The address alone identifies an `ip_address`, and pod networks overlap between clusters. |
| Pods that have ended, unless `finished_pods` | They run nothing, and on a CI cluster they are most of the pods. |
| Workloads of clusters with no collector (dev, prod) | Only their Argo CD Applications are seen, through the cluster that runs Argo CD. |
| Argo CD cluster Secrets, repository credentials, Application history and operation state | Tokens; or not inventory. |
| Events, metrics, logs | Not inventory. |
| Real-time updates | A run lists everything. Informers (watch) per resource, with a resync, would turn changes into batches within seconds instead of at the next run; the role already grants `watch`. |
