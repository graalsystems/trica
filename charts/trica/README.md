# trica Helm chart

Deploys the trica server. PostgreSQL is external; the chart reads its URL from an existing
Secret and refuses to render a server without one (`server.enabled: false` installs a remote
collector only).

```bash
helm install trica ./charts/trica -n trica --set database.existingSecret=trica-db
```

Nothing in the chart is specific to one site: no secret manager, policy engine, CNI or ingress
controller is assumed. `values.schema.json` rejects unknown and mistyped keys. Three example values
files are in [`examples/`](examples/): [`remote-collector.yaml`](examples/remote-collector.yaml) (a
collector without a server), [`minimal.yaml`](examples/minimal.yaml) (the database Secret
and the image, nothing else) and [`production.yaml`](examples/production.yaml) (Ingress, OIDC,
restricted NetworkPolicy, collectors, transport). Where the image comes from is in
[getting started](../../docs/getting-started.md#the-image).

## Values

| Key | Default | Meaning |
|---|---|---|
| `server.enabled` | `true` | `false` installs no server (no Deployment, Service, ConfigMap, NetworkPolicy or database): a [remote collector](#remote-collector) only. The chart refuses `collect`, `transport`, `live`, `ingress`, `backup`, `serviceMonitor` and `podDisruptionBudget` then. |
| `strategy` | `{}` | The server Deployment's update strategy. `{type: Recreate}` when the transport CA claim is ReadWriteOnce: a rolling update would wait for the volume. |
| `database.existingSecret` | `""` (required with a server) | Secret holding the PostgreSQL URL. Mounted as a file, never as an environment variable. |
| `database.urlKey` | `database-url` | Key of that Secret. |
| `config` | see `values.yaml` | Server configuration ([reference](../../docs/reference/configuration.md)); `http.addr` and `database.url_file` are set by the chart. |
| `schemaOverlays` | `{}` | Custom schema files, one key per file, mounted under `/etc/trica/schema/`. |
| `image.repository` / `tag` / `digest` | `ghcr.io/graalsystems/trica` / appVersion / `""` | A digest takes precedence over the tag. |
| `hostAliases` | `[]` | Extra `/etc/hosts` entries of the server pod (`ip` and `hostnames`, rendered as is): pin a name, e.g. the OIDC issuer, to an internal address when DNS answers one the pod cannot reach. The name in the URL, and so TLS verification, is unchanged. Does not apply to the backup CronJob. With `networkPolicy.egressTo` set, allow that address there. |
| `replicaCount` | `1` | Migrations and the sweep are safe with several replicas (ADR 0014). |
| `service.type` / `port` | `ClusterIP` / `8080` | |
| `ingress.enabled` | `false` | An Ingress for the HTTP port (UI, API, MCP); needs `ingress.hosts`. With the default NetworkPolicy, add the ingress controller's namespace to `networkPolicy.ingressFrom`. |
| `ingress.className` / `annotations` / `hosts` / `tls` | `""` / `{}` / `[]` / `[]` | Controller-agnostic: the class (cluster default when empty), the annotations your controller needs, host names, standard Ingress TLS entries. |
| `imagePullSecrets` | `[]` | For a private registry. |
| `deviceTypes.existingClaim` / `subPath` | `""` / `""` | PersistentVolumeClaim holding the operator's device models and face images, mounted read-only at `/etc/trica/devicetypes` and configured as `devicetypes.extra_dir` ([layout](../../docs/reference/devicetypes.md#your-own-models-and-images)). Read at start. |
| `theme.builtin` | `""` | A theme shipped in the image: `default` (as before) or `flat`. Exclusive with `theme.existingConfigMap`. |
| `theme.url` / `sha256` | `""` / `""` | A theme archive (zip) downloaded once from an `https` URL, kept in PostgreSQL, and verified against `sha256` before anything reads it: a mismatch applies nothing. Both are required together; exclusive with `builtin` and `existingConfigMap`. |
| `theme.locked` | `false` | The theme above always wins: an administrator's choice in the console (stored in PostgreSQL, shared by every replica) is ignored and the API refuses to change it. Needs one of the sources above. |
| `theme.existingConfigMap` / `archiveKey` | `""` / `""` | A ConfigMap holding your theme, mounted read-only at `/etc/trica/theme` (a directory mount, so an edited ConfigMap is picked up within a minute, no restart). With `archiveKey`, the key that holds a zip archive (`kubectl create configmap trica-theme --from-file=theme.zip`); without it, the keys are the files of the theme (`--from-file=my-theme/`). A theme that fails validation is logged and counted, never fatal ([format](../../docs/reference/themes.md)). Set the theme here, not in `config.web.theme`. |
| `portal.enabled` | `false` | Portal listener on its own port and Service port (ADR 0079): the portal only, no API token, no probe nor metric. Needs `config.auth.oidc`; the server refuses to start without it. |
| `portal.port` | `8082` | Listen and Service port of the portal. |
| `portal.ingressFrom` | `[]` | Peers allowed on the portal port (the proxy in front of it); empty means any pod of the namespace. |
| `portal.deployment.enabled` | `false` | The portal in a Deployment, ServiceAccount, ConfigMap, Service (`<fullname>-portal`, ClusterIP) and NetworkPolicy of its own, in the [portal role](../../docs/reference/security.md#the-portal-role) (ADR 0080). Needs `portal.enabled`; the server's Deployment then opens no portal port. Its pods mount the configuration, the database URL, a theme ConfigMap and `/tmp`, nothing else. They are ready once the server's Deployment has migrated the database. They carry `app.kubernetes.io/name: trica-portal`: admit that label on the database side if it filters its clients. |
| `portal.deployment.replicaCount` / `resources` | `1` / `{}` (the chart's `resources`) | |
| `portal.deployment.serviceAccount.create` / `name` / `annotations` | `true` / `""` / `{}` | No token is mounted. The name must differ from the server's. |
| `portal.deployment.podLabels` / `podAnnotations` | `{}` | Of the portal's pods only: `podLabels` and `podAnnotations` are not applied to them. |
| `portal.deployment.egressTo` | `[]` | Egress besides DNS: the database and the identity provider. Empty: `networkPolicy.egressTo`. |
| `transport.enabled` | `false` | Mutual-TLS endpoint for agents, on its own port and Service port (ADR 0025). Needs `transport.hosts` and `transport.existingClaim`; the chart refuses to render without them. |
| `transport.port` / `hosts` | `8443` / `[]` | Listen port; names and IPs agents dial (the server certificate's). |
| `transport.existingClaim` / `subPath` | `""` / `""` | PersistentVolumeClaim holding the CA (`ca.pem`, `ca-key.pem`). Losing it un-enrols every agent; ReadWriteMany with several replicas. |
| `transport.ingressFrom` | `[]` | Peers allowed on the transport port; empty means any pod of the namespace. |
| `networkPolicy.enabled` | `true` | Ingress on the HTTP port, and on the portal and transport ports when enabled. |
| `networkPolicy.ingressFrom` | `[]` | Allowed peers; empty means any pod of the namespace. |
| `networkPolicy.egressTo` | `[]` | Egress rules besides DNS; empty leaves egress open. List the database when set. |
| `serviceMonitor.enabled` / `interval` / `labels` | `false` / `30s` / `{}` | Prometheus Operator scrape of `/metrics`. |
| `podDisruptionBudget.enabled` / `minAvailable` | `false` / `1` | |
| `resources` | 100m / 128Mi requested, 512Mi limit | |
| `podSecurityContext`, `securityContext` | non-root 65532, read-only root, no capabilities, RuntimeDefault seccomp | |
| `serviceAccount.create` / `name` / `annotations` | `true` / `""` / `{}` | The token is not mounted, except with `collect.kubernetes.rbac.enabled`. |
| `collect.enabled` | `false` | The server runs collectors on schedule ([reference](../../docs/reference/collectors.md)). Needs `collect.targets` or `collect.targetsConfigMap`. |
| `collect.targets` | `[]` | Targets, rendered into the chart ConfigMap as the targets file. Credentials are `file:` references, never values. |
| `collect.targetsConfigMap` / `targetsKey` | `""` / `targets.yaml` | An existing ConfigMap holding the targets file instead of `collect.targets`. |
| `collect.secrets` | `[]` | Existing Secrets to mount at `/var/run/secrets/collect/<name>/` (one file per key), for targets' `file:` references. |
| `collect.configMaps` | `[]` | Existing ConfigMaps to mount as directories at `/etc/trica/collect/configmaps/<name>/` (one file per key, edits reach the pod without a restart): the application catalog a `catalog` target reads ([ADR 0071](../../docs/adr/0071-application-catalog.md)). Never a credential. |
| `collect.kubernetes.rbac.enabled` | `false` | ClusterRole and binding, read-only (`get`/`list`/`watch`, no Secrets, no ConfigMaps), for a `kubernetes` target with address `in-cluster`; mounts the service account token. |
| `collect.kubernetes.rbac.argocd` / `argocdNamespace` | `false` / `argocd` | With the target's option `argocd: true` (ADR 0069): a Role and binding in `argocdNamespace` granting `get`/`list`/`watch` on `applications.argoproj.io` and nothing else (not the Secrets where Argo CD keeps its clusters' credentials). Needs `rbac.enabled`. |
| `collect.kubernetes.rbac.storage` / `nginx` / `networkPolicies` / `cilium` | `false` each | One more `get`/`list`/`watch` rule set in the ClusterRole each (ADR 0075), to turn on with the target's option that needs it: `links_storage` (volume claims and storage classes), `endpoints_nginx` (VirtualServers), `links_network_policies` (NetworkPolicies), `links_cilium` (CiliumNetworkPolicies). Needs `rbac.enabled`. |
| `live.enabled` | `false` | The live topology overlay ([reference](../../docs/reference/configuration.md#live-topology-overlay), ADR 0041): the server reads link throughput and state from a Prometheus-compatible endpoint. Needs `live.config.url` and `live.config.sources`. |
| `live.config` | `{}` | The server's `live` block, rendered as is and checked by the values schema. Credentials are `file:` references to `live.secrets`, never values. |
| `live.secrets` | `[]` | Existing Secrets to mount at `/var/run/secrets/live/<name>/` (one file per key), for `live.config`'s `file:` references. |
| `desk.existingConfigMap` | `""` | An existing ConfigMap holding the service desk definitions (one key per file), mounted read-only at `/etc/trica/desk` (a directory mount). The render fails unless `config.desk.definitions_dir` is that path ([Service desk](#service-desk)). |
| `desk.secrets` | `[]` | Existing Secrets to mount at `/var/run/secrets/desk/<name>/` (one file per key), for the `file:` references of `config.desk`. |
| `backup.enabled` | `false` | Renders the backup CronJob below. |
| `backup.schedule` | `17 2 * * *` | Cron schedule. |
| `backup.existingClaim` | `""` (required when enabled) | PersistentVolumeClaim receiving the archives. |
| `backup.subPath` | `""` | Subdirectory of the claim. |
| `backup.image.repository` / `tag` | `ghcr.io/graalsystems/trica-ops` / appVersion | The `ops` image (`docker build --target ops .`): the server binary plus `pg_dump` 18. Build it with that command when you cannot pull it. |

## First token

A new release has no credential. Create one in the running pod (the image is distroless: call
`trica` directly, and pass the configuration the chart mounts). The token is the only thing on
stdout, shown once; metadata goes to stderr:

```bash
TOKEN=$(kubectl -n trica exec deploy/trica -- trica token create --config /etc/trica/trica.yaml \
  --name claude-code --owner you --roles admin --scopes write)
kubectl -n trica exec deploy/trica -- trica token list --config /etc/trica/trica.yaml
kubectl -n trica exec deploy/trica -- trica enrol create --config /etc/trica/trica.yaml \
  --binding agent:host-01 --ttl 24h        # needs transport.enabled; prints where ca.pem is
```

Whoever may `kubectl exec` into the pod already has the database URL, so limit that right with
cluster RBAC ([security](../../docs/reference/security.md#minting-the-first-token)). The server
must have started once (it migrates). `kubectl exec` without `-t` keeps stdout and stderr apart,
so `$(…)` captures the token only. No chart change is needed.

## Collectors

With `collect.enabled`, the server collects from the listed targets (one replica at a time: the
others wait on an advisory lock). Devices are reached from the server pod: with
`networkPolicy.egressTo` set, list them there. Example, an Arista switch whose password lives in a
Secret you created (`kubectl create secret generic arista-credentials --from-file=password`):

```yaml
collect:
  enabled: true
  secrets: [{name: arista-credentials}]
  targets:
    - kind: arista
      name: sw-a1
      address: https://192.0.2.10
      username: monitor
      password: file:/var/run/secrets/collect/arista-credentials/password
```

For devices the cluster cannot reach, run `trica collector` next to them instead
([remote collector](#remote-collector)).

A `unifi` target reads the UniFi Site Manager cloud API, not a device: the server pod needs egress to
`api.ui.com:443` (an `ipBlock` of `0.0.0.0/0` on port 443 with `networkPolicy.egressTo` set, since a
NetworkPolicy cannot name a host, or an `HTTPS_PROXY`). Its API key is a file reference like any other,
for instance `collect.secrets: [{name: unifi-key}]` mounted at `/var/run/secrets/collect/unifi-key/key`.

A `unifi` target with `options.api: network` reads a console on the LAN, which the cluster usually cannot reach: run it with `trica collector` next to the console (ADR 0060).

## Remote collector

`remoteCollector` runs [`trica collector`](../../docs/reference/collectors.md#mode-2-a-remote-collector)
as a Deployment of one replica, for equipment the server cannot reach, or to keep equipment
credentials off the server's pod. The steps (CA, one token per target) are in the
[reference](../../docs/reference/collectors.md#on-kubernetes); an install without a server is
[`examples/remote-collector.yaml`](examples/remote-collector.yaml). The image, pull secrets,
security contexts and grace period are the release's; everything else is its own.

The chart renders no NetworkPolicy for the collector: restrict its egress (equipment, DNS, the
server's transport port) with your own, selecting `app.kubernetes.io/name: trica-remote-collector`.
With the server's NetworkPolicy and a collector of another namespace, list that namespace in
`transport.ingressFrom`.

| Key (under `remoteCollector.`) | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Renders the Deployment, ConfigMap, ServiceAccount and state claim. |
| `serverUrl` | `""` (required) | `https://host:port` of the server's transport. |
| `serverName` | `""` | Name checked in the server certificate, one of `transport.hosts`; needed when `serverUrl` is an address. |
| `ca.existingConfigMap` / `key` | `""` (required) / `ca.pem` | The server's CA certificate, from `trica enrol ca`. |
| `targets` or `targetsConfigMap` / `targetsKey` | `[]` / `""` / `targets.yaml` | What to collect, one of the two, as `collect.*`. |
| `secrets` / `configMaps` | `[]` | As `collect.secrets` and `collect.configMaps`, mounted at the same paths, so a target moves unchanged. |
| `enrolment.existingSecret` | `""` | Secret of one-time tokens, key `<kind>_<name>` per target, mounted at `/var/run/secrets/enrol/`. Optional for the pod: delete it once enrolled. |
| `enrolment.files` | `{}` | Source (`arista:sw-a1`) to another key; required with `targetsConfigMap`. |
| `state.existingClaim` | `""` | Claim for the state directory (certificates, keys, spool). Empty: the chart creates `<name>-state`, kept on uninstall. |
| `state.size` / `storageClassName` | `2Gi` / `""` | Of the created claim. A spool holds up to 64 MiB per target. |
| `strategy` | `{type: Recreate}` | The claim is ReadWriteOnce. |
| `logLevel` / `flushInterval` | `info` / `""` (30s) | |
| `metrics.port` | `9102` | `/metrics` and the readiness probe on it; `0` turns both off. No Service or ServiceMonitor: scrape the pod. |
| `serviceAccount.create` / `name` / `annotations` | `true` / `""` / `{}` | Its own account, never the server's. |
| `kubernetes.rbac.enabled` / `argocd` / `argocdNamespace` | `false` / `false` / `argocd` | The same read-only role as `collect.kubernetes.rbac`, bound to the collector's account, for an `in-cluster` target; mounts the token. |
| `kubernetes.rbac.storage` / `nginx` / `networkPolicies` / `cilium` | `false` each | The same optional rules as `collect.kubernetes.rbac` (ADR 0075), each to turn on with the target's option that needs it: `links_storage`, `endpoints_nginx`, `links_network_policies`, `links_cilium`. Needs `rbac.enabled`. |
| `kubernetes.serviceAccountToken` | `false` | Mounts the token when the rights are granted outside the chart. |
| `resources`, `podAnnotations`, `podLabels`, `nodeSelector`, `tolerations`, `affinity` | | Of the collector's pod. |

## Live topology

With `live.enabled`, the topology can overlay link throughput and state read by the server from a
Prometheus-compatible endpoint; the browser never reaches it. With `networkPolicy.egressTo` set,
list the endpoint there. Example, with the password in a Secret you created
(`kubectl create secret generic metrics-credentials --from-file=password`):

```yaml
live:
  enabled: true
  secrets: [{name: metrics-credentials}]
  config:
    url: https://metrics.example.net/prometheus
    username: trica-reader
    password: file:/var/run/secrets/live/metrics-credentials/password
    sources:
      - kind: node
      - kind: arista
        matchers: {job: arista-exporter}
```

## Service desk

The desk is turned on by `config.desk` and needs `config.auth.oidc.interactive_clients`
([ADR 0074](../../docs/adr/0074-service-desk-module.md)). Its definitions are files in a ConfigMap
you create (`kubectl create configmap trica-desk --from-file=my-definitions/`), its credentials are
files of Secrets you create; the chart holds neither.

```yaml
desk:
  existingConfigMap: trica-desk
  secrets: [{name: desk-credentials}]
config:
  auth:
    oidc:
      issuer: https://sso.example.com/realms/example
      audience: [trica]
      interactive_clients: [trica-ui]
  desk:
    definitions_dir: /etc/trica/desk
```

A Secret listed in `desk.secrets` is read at `/var/run/secrets/desk/<name>/<key>`.

## Backup

A PostgreSQL operator with WAL archiving (CloudNativePG, Zalando, a managed service) takes its own
physical backups with point-in-time recovery: leave `backup.enabled` off there. The CronJob is for standalone
installs, where PostgreSQL has nothing of its own: it runs `trica backup --dir /backups` on the
schedule with the same database Secret as the server (a mounted file, no credential in values) and
writes `trica-<timestamp>.dump` to the claim. It never deletes: prune the volume yourself. For an
S3-compatible target use a claim backed by an S3 CSI driver, or copy the archives off with a job of
your own; the chart holds no object-storage credentials. Restore is attended, not scheduled:
see [`deploy/compose/README.md`](../../deploy/compose/README.md) for the procedure, which is the same
command with the same image (`kubectl run`, scale the server to 0 first) and
[ADR 0021](../../docs/adr/0021-backup-restore.md).

## Authentication (OIDC)

Everything under `config` is passed to the server as is ([configuration](../../docs/reference/configuration.md)).
Any OpenID Connect provider works; the UI is a public PKCE client, so no client secret exists:

```yaml
config:
  auth:
    oidc:
      issuer: https://sso.example.com/realms/example
      audience: [trica]
    group_roles:
      infra-admins: [admin]
  web:
    oidc:
      client_id: trica-ui
```

When the server pod cannot reach the address DNS gives for the issuer, pin its name to one it can
reach with `hostAliases`:

```yaml
hostAliases:
  - ip: 192.0.2.10
    hostnames: [sso.example.org]
```

## Tests

```bash
helm lint charts/trica --set database.existingSecret=ci
helm unittest charts/trica
for f in charts/trica/examples/*.yaml; do helm template ci charts/trica -f "$f" | kubeconform -strict -summary; done
```
