# ADR-0069: Applications and environments, discovered from Kubernetes and Argo CD

- **Status**: accepted (2026-10). Amends [ADR 0011](0011-impact.md) only by test (no
  rule changes) and extends the Kubernetes collector.
- **Concerns**: `internal/schema/builtin.yaml`, `internal/collect/kubernetes`, `charts/trica`
  (`collect.kubernetes.rbac`), `web/src/pages/AppInstances.tsx`, `docs/reference/`. The schema
  change is additive.

## Context

The application layer (`application`, `component`, `component_instance`, `environment`,
`endpoint`) existed in the schema but nothing filled it. The production estate is three k3s
clusters (build, dev, prod) with one Argo CD on build managing all three: 203 Applications on
2026-10-26, named `<tenant>-<component>-<env>`, in projects `tenant-<x>` or the platform's.
Only the build cluster runs a trica collector; the dev and prod workloads are not read, but
Argo CD describes them.

## Decision

1. **One environment per cluster.** The Kubernetes collector takes `environment` (default: the
   cluster name) and `environment_kind` (default guessed from the name). It emits the
   `environment`, `k8s_cluster deployed_in environment`, and `namespace deployed_in <x>` for a
   namespace labelled `trica.io/environment=<x>` (the label overrides the cluster's).
2. **Applications from labels, no new API call.** A workload with `app.kubernetes.io/part-of`
   gives the application; its component is the `component` label, else the `name` label, else
   the workload name; the workload gives a `component_instance` that `runs_on` it. Version: the
   `version` label, else the first image tag. Workloads with no `part-of` and no Argo CD owner
   produce nothing. Jobs are never instances.
3. **Argo CD** (`argocd: true` on the collector of the cluster that runs it): a read-only list of
   `applications.argoproj.io` in `argocd_namespace`. Each Application is a `component_instance`
   in the environment of its destination: this cluster for `in-cluster` or the API server's
   own address, else the environment named by `argocd_clusters` (server or name to environment),
   else the server's host with a warning. The application is, in order: `trica.io/application`
   (annotation or label), the platform projects (`argocd_platform_projects`, all under
   `platform`), `part-of`, the project `tenant-<x>`, any other named project but `default` (a project groups
   what one team deploys: its Applications are components of one application), the Application's
   name without its environment suffix. Health and sync status are attributes; the version is
   `targetRevision@<short sha>` unless a label or image gave one. The repository address is
   kept without credentials, query or fragment.
4. **One key, so one object.** An instance is identified by
   `application/component/environment/namespace` (each slugged; an empty namespace is `-`). The
   label view and the Argo CD view, even from two collectors, give the same key and the engine
   merges them (ADR 0006). With Argo CD off, a workload that carries only an Argo CD label
   gets an application only if it also has a component label (Application named
   `<application>-<component>-<env>`); otherwise nothing is guessed.
5. **Endpoints.** An ingress host that serves a service selecting the pods of an instance's
   workload is an `endpoint` (`https://<host>`), `exposed_by` the instance.
6. **Schema.** `environment` gains `kind` and `cluster`; `component_instance` gains `health` and
   `sync_status` and is a child of `component`; `application` gains `hosting` (`self`, `saas`)
   and `vendor` for applications declared by hand; relation `deployed_in` from
   `component_instance`, `k8s_cluster` and `namespace` to `environment`.
7. **Never read the Argo CD cluster Secrets.** They hold bearer tokens. The cluster to
   environment mapping is an option, not read from the cluster.
8. **Chart.** `collect.kubernetes.rbac.argocd: true` adds a Role and RoleBinding in
   `collect.kubernetes.rbac.argocdNamespace` (default `argocd`) with `get`, `list`, `watch` on
   `applications.argoproj.io`: a namespaced grant, not a ClusterRole rule.
9. **UI.** An application's Overview starts with "Instances by environment": its instances
   (under its components), grouped by the environment they are deployed in, with health, version
   and sync status.

## Consequences

- Impact (ADR 0011) needs no new rule: a cluster or node down takes its pods down, the workload
  when every pod is gone, then the instance (`runs_on`). A failure never climbs from an instance
  to its application. `TestImpactReachesApplicationInstances` guards it.
- dev and prod are known only through Argo CD (instance, health, sync, version, and since the
  amendment below their controllers) until a collector runs there; their pods and nodes are not
  in the inventory.
- `platform-apps` (project `default`) becomes an application of its own unless `default` is listed in
  `argocd_platform_projects` (the reference deployment does).
- The `<application>-<component>-<env>` naming is a convention: an estate that does not follow
  it sets `trica.io/application` and `trica.io/component` on the Application.
- A scp-style repository address (`git@host:org/repo`) is kept as `host:org/repo`.

## Alternatives rejected

- Reading the Argo CD cluster Secrets for the names: secrets of that kind carry tokens.
- A ClusterRole rule for `applications`: it would grant every namespace for what lives in one.
- Guessing an application from an Argo CD label alone: wrong guesses are noise in a CMDB.

## Amendment (2026-10-27): the platform's tools installed outside Argo CD

Measured in production after the first run: Argo CD itself, Cilium and Tekton are installed
outside Argo CD and carry `app.kubernetes.io/part-of`, so each became an application of its own
(`argocd`, `cilium`, five `tekton-*`). The option `platform_namespaces` lists the namespaces of
such tools: a labelled workload there is the component `<part-of>` of the application
`platform`. Elsewhere `part-of` keeps naming an application.

## Amendment (2026-10-28): what Argo CD says it runs on the other clusters

Collecting dev and prod directly needs a token that can read their pods, so their environment
values in clear: a secret-tier credential. The Application objects trica already reads carry
`status.resources`, the controllers Argo CD manages. For a destination that is not the cluster the
collector reads, those Deployments, StatefulSets, DaemonSets and CronJobs become `workload`s in a
`k8s_cluster` named after the environment (one environment per cluster), and the instance `runs_on`
them. No new permission, no new secret. What it cannot give: pods, nodes (which server runs it),
replica counts, per-resource health (Argo CD 3 keeps it in the resource tree, served by its API
only). The cluster's identity is its name, so a collector added there later completes the same
objects.

## Amendment (2026-12-23): an annotated Application of a platform project

`trica.io/application` comes first in the order of decision 3, yet the workloads of an
Application of a platform project that carried it were still filed under `platform`. They now
follow it, as the component of their `component` label (else the Application's), whatever their
`part-of` label or namespace says. An annotation whose value is `platform` changes nothing. This
needs the Application to be read: when the list of Applications fails, those workloads are placed
by their labels alone, as before.

## Amendment (2026-12-23): platform tools as applications

One `platform` application hides the tools one actually asks about (the registry, the storage
driver...). The option `platform_applications` maps the name of an Argo CD Application without
its environment suffix, exactly, to an application; the Applications of the platform projects it
does not list stay under `platform`. No wildcard: each tool that leaves `platform` changes the
identity of its instances, so each is named.

A split tool keeps the component label of its workloads as their component, and the table is
also applied to the Argo CD label of a workload whose Application was not read (Argo CD off, or
the list failed). Identities are therefore the same with and without that read, where otherwise
a failed list would file the workloads by `part-of` and create a second set of objects. Two
things live only on the Application and are lost without the read: `trica.io/component` and
`trica.io/application`.

## Amendment (2026-12-23): unlabelled tools by namespace

Some tools are installed with no `part-of` label and by no Argo CD Application (certificate
manager, ingress controller, cluster DNS, virtual IP...): "no label, no application" leaves them
out of the application layer. The option `namespace_applications` maps an exact namespace to
`application` or `application/component`. It is the last placement rule, so nothing that was
already filed changes identity, and it skips any workload that carries the Argo CD instance
label: such a workload is its Application's, and filing it by namespace while the Application is
not read would give it a second identity. Without a component in the entry, the component is the
`app.kubernetes.io/name` label (else the workload's name) without the application prefix.
An Argo CD Application stays the better source when there is one.

## Amendment (2026-12-23): the project naming convention is two options (issue 242)

Point 3 had one estate's convention compiled in: the project `tenant-<x>` is the application
`<x>`, and `tenant-<x>-ci` is its CI. Both are now options of the target:
`argocd_project_prefix` (default `tenant-`) and `argocd_project_suffixes` (default `[-ci]`;
the first listed suffix that matches is removed, once; `[]` removes nothing). An explicit empty
prefix means the project name starts with `<x>`, for estates named `<x>-prod`; `default` still
names nothing. With neither option set, no identity changes. The application `platform` and the
component rule (the Application's name without the application's prefix and the environment's
suffix) stay built in; `trica.io/application` and `trica.io/component` override them.

A deployment that relies on the defaults should set both options: a later release may empty the
defaults, with an upgrade note.
