# Running collectors

Collectors (`internal/collect/<kind>`) read equipment and submit batches; they never write to a
device and never write the inventory (only `internal/reconcile` does, ADR 0005). This page is
about running them on a schedule: `internal/collect/runner`, which both modes below share. Design:
[ADR 0026](../adr/0026-collector-runner.md). What is and is not proven:
[STATUS](../plan/STATUS.md), row 37. Each collector's own mapping and settings are in its README
(`internal/collect/<kind>/README.md`).

## The targets file

One YAML file lists what to collect from. Unknown keys are an error, as are a missing `kind` or
`name`, two targets with the same `kind:name`, and a password that is not a reference: a typo or
a pasted secret stops the start instead of collecting nothing.

| Key | Meaning |
|---|---|
| `kind` | The collector module: `arista`, `catalog`, `intune`, `kubemetrics`, `kubernetes`, `maas`, `mikrotik`, `pfsense`, `redfish`, `synology` or `unifi` today. `GET /api/v1/collectors` (or the Collectors page) is the authoritative list of what this build knows. |
| `name` | Identifies the target. The batch source is `<kind>:<name>`, which is also the key of the health board and of the logs. |
| `address` | Where to connect; the form depends on the collector (examples below). |
| `username` | Account name, for the collectors that use one. |
| `password` | **A reference, never a value**: `file:/path` (a mounted Secret; a trailing newline is trimmed) or `env:NAME`. |
| `tls` | `ca_file`, `insecure` (explicit, per target), `min_version`. |
| `timeout` | Bound of one run, `30s` by default. |
| `interval` | Time between runs, `5m` by default. |
| `domain` | Routing domain (VRF, site, network) the addresses and prefixes the target reports are unique in, stamped on all of them: the same private address under two domains is two objects ([ADR 0036](../adr/0036-identity-scope.md)). Empty (default): the global domain. Letters, digits, `.`, `_`, `:`, `-`, at most 64; anything else stops the start. Set it before the first run: changing it creates new objects. |
| `options` | Collector-specific settings; unknown keys are an error. |
| `options.vlan_domain` | Arista, MikroTik, pfSense: the layer-2 domain the target's VLANs are identified in (`<domain>:<vid>`), `default` when unset. Targets on the same network use the same domain, so a VLAN seen by a switch and by the firewall is one object ([ADR 0050](../adr/0050-vlan-layer2-domain.md)). MAAS has `options.vlan_domains`, a map from fabric name to domain (a fabric not listed is its own domain), and `options.untagged_vids`, a map from fabric name to the VID the switches use for the fabric's untagged VLAN, which MAAS reports as VID 0. |

### Checking a targets file

`trica collector check --targets FILE` builds every target the way the server and the remote
collector do at start, and stops there: no equipment is contacted and no password is read, so
it runs in a merge request. It prints one `refused:` line per target that cannot be built (an
unknown kind, an unknown option, a value the collector refuses, a bad `domain`) and exits
non-zero; a file that does not parse (unknown key, duplicate `kind:name`, a password that is not
a reference) is reported first, alone, and a file with no target is refused. Run it with the
binary of the version that will read the file: options differ between versions.

It does not prove that a target can collect. Addresses, credentials and rights are only tried by
a run. One thing is read from disk: the `tls.ca_file` of the collectors that load it while being
built, so those files must exist where the check runs.

One example per kind (documentation addresses, names and MACs; nothing here is a real device):

```yaml
targets:
  - kind: arista               # eAPI (EOS)
    name: sw-a1
    address: https://192.0.2.10
    username: monitor
    password: file:/var/run/secrets/collect/arista-credentials/password
    interval: 5m

  - kind: mikrotik             # RouterOS API
    name: sw-a2
    address: 192.0.2.11        # port 8728, or 8729 with options.tls
    username: monitor
    password: file:/var/run/secrets/collect/mikrotik-credentials/password
    options:
      tls: true
      role: switch
      skip: [health]

  - kind: pfsense              # pfSense REST API v2; password is the API key
    name: fw-a1
    address: 198.51.100.1:443
    password: file:/var/run/secrets/collect/pfsense-key/key
    tls: {ca_file: /etc/trica/lab-ca.crt}
    options:
      skip: [nat]
      vlan_domain: default     # the same as the switches': one VLAN object, not two

  - kind: redfish              # a server's BMC
    name: srv-01
    address: 198.51.100.21
    username: trica-ro
    password: env:SRV_01_BMC_PASSWORD
    options:
      log_days: 7

  - kind: intune               # laptops, desktops, phones and tablets, from Intune (and Entra ID) through Microsoft Graph
    name: contoso
    password: file:/var/run/secrets/collect/contoso/client-secret   # the app registration's client secret
    interval: 1h
    options:
      tenant_id: 00000000-0000-0000-0000-000000000000
      client_id: 00000000-0000-0000-0000-000000000000
      entra_devices: false

  - kind: synology             # a Synology NAS (DSM 7), Web API over HTTPS
    name: nas-a1
    address: https://192.0.2.57:5001     # the DSM HTTPS port
    username: trica                      # a dedicated administrators-group account, no 2-step verification
    password: file:/var/run/secrets/collect/nas-a1/password
    tls: {ca_file: /etc/trica/nas-a1.crt}
    options:
      skip: [containers]

  - kind: maas                 # password is the API key; username is not used
    name: lab
    address: http://198.51.100.30:5240
    password: file:/var/run/secrets/collect/maas-key/key

  - kind: unifi                # UniFi Site Manager (cloud); password is the API key, no address
    name: office
    password: env:UNIFI_API_KEY          # or file:/var/run/secrets/collect/unifi-key/key
    domain: office-a                     # LAN addresses repeat across sites (ADR 0036)
    interval: 5m
    options:
      hosts: [office-a]                  # optional: consoles to read; default every console of the key
      roles: ["UAH-DOOR=access_control"] # optional: shortname or model = device role
      isp_metrics: true                  # optional, default true: latency, loss and uptime of the active Internet access

  - kind: kubernetes           # inside the cluster: the pod's service account
    name: prod
    address: in-cluster
    options:
      cluster: prod
      finished_pods: false     # default: pods that have ended are not collected

  - kind: kubernetes           # from outside: a kubeconfig
    name: lab
    address: https://203.0.113.5:6443
    password: file:/var/run/secrets/collect/lab-token/token
    options:
      cluster: lab
      kubeconfig: /etc/trica/lab.kubeconfig

  - kind: kubernetes           # from outside, no kubeconfig: the URL, a token and the CA
    name: edge
    address: https://203.0.113.6:6443
    password: file:/var/run/secrets/collect/edge-token/token
    tls: {ca_file: /etc/trica/edge-ca.crt}
    options:
      cluster: edge
```

`unifi` is the first collector that reaches an Internet service rather than a device on your
network: it reads `https://api.ui.com` (the UniFi Site Manager API) with an API key that covers
**every console of the UniFi account** that created it (restrict a target with `options.hosts`,
and prefer a key from a dedicated account with the least role that sees the consoles). The server
needs egress to `api.ui.com:443`; `HTTPS_PROXY` is honoured. A NetworkPolicy cannot name a DNS
name: with `networkPolicy.egressTo` set, allow port 443 to the Internet (`ipBlock: 0.0.0.0/0`) or
send the traffic through a proxy you allow. The answers carry the account's e-mail, name and
permissions and the console's location; none of it is decoded, stored or logged
([ADR 0057](../adr/0057-unifi-site-manager.md), [the module's README](../../internal/collect/unifi/README.md)).
Each run also asks for the last 30 minutes of the site's ISP metrics (`GET /v1/isp-metrics/5m`) and
keeps the newest period's latency, maximum latency, packet loss and uptime on the Internet access of
the WAN in use, as curves; `isp_metrics: false` turns that call off, and a failing call is a warning,
never a failed run ([ADR 0059](../adr/0059-unifi-isp-metrics.md)).

The Site Manager API says nothing about where a device stands: people place the access points and
readers in a site, building or room (`located_in`, declared from the object page or a declaration
file), which gives them a site; a collector's own `located_in` is dropped with a warning
([ADR 0058](../adr/0058-placing-devices-outside-racks.md)).

With `options.api: network` a `unifi` target reads one console's own Network Integration API
instead (`address` is the console, `https://192.0.2.1`; the key is created on the console), from the
LAN, so it runs with `trica collector` next to the console, with the same `domain` as the cloud
target: one device per MAC, the ports of each device with their PoE (`poe_status`, `poe_standard`),
and `uplinked_to` from each device to the device it reaches the network through. The API names no
uplink port, so no cable is deduced (the topology page draws the uplink as a device-level line,
[ADR 0062](../adr/0062-topology-uplinks.md)); clients are never requested
([ADR 0060](../adr/0060-unifi-network-integration-api.md)). Synthesised from the specification,
never run against a console. When trica cannot reach the console, `options.console: <hostId>` (the `id`
of `/v1/hosts`) reads the same API through the cloud connector of `https://api.ui.com` (`address`
empty or that URL, nothing else): the key must be created by the **owner** of the console, a
non-owner key gets a 403 that the run reports. GET only, never run with an owner key
([ADR 0060, amendment](../adr/0060-unifi-network-integration-api.md)).

```yaml
  - kind: unifi
    name: office-lan
    address: https://192.0.2.1
    password: file:/etc/trica/unifi-console-key
    domain: office-a
    options:
      api: network
      sites: [default]        # optional
```

A `synology` target reads one NAS through the DSM Web API: the device with its serial number and
health, its interfaces and addresses, each drive (temperature, health, wear), the installed packages,
the running container images and the USB UPS (`powered_by`). It only sends the form `POST`s of an
allow-list of read calls, with the credentials in the body and never in a URL, and always logs out.
DSM answers these APIs only to an account of the `administrators` group: create a dedicated one,
without 2-step verification, used only by trica
([ADR 0064](../adr/0064-synology-dsm-collector.md), [the module's README](../../internal/collect/synology/README.md)).
Recorded from one DS1821+ (DSM 7.4.1), never run against DSM 6.

An `intune` target reads the equipment of the company's people from one Microsoft tenant, through
Microsoft Graph v1.0: a `device` per Intune managed device (role `laptop`, `desktop`, `phone` or
`tablet`; model, operating system, `compliance`, `ownership`, `encrypted`, `last_check_in`) and the
`person` who uses it (`used_by`, by lower-cased e-mail, the same person the catalog declares). With
`options.entra_devices: true` it also reads the devices registered in Entra ID: a managed device is
one object whichever view reports it (the Entra device id), and the devices Intune does not manage
appear with `management: entra`. A serial number that is a firmware placeholder (`Default string`,
`To Be Filled By O.E.M.`, zeros) is never an identity, so two laptops are never merged. It is read-only:
one `POST` to the token endpoint (OAuth 2.0 client credentials), then `GET` only.
In Entra admin center, register an application (single tenant), create a client secret (the target's
`password`, a reference), add the Microsoft Graph **Application** permissions
`DeviceManagementManagedDevices.Read.All` and, with `entra_devices`, `Device.Read.All`, and **grant
admin consent**; an Intune licence must be active. Without consent the run fails and its health message
names the missing permission. The server needs egress to `login.microsoftonline.com:443` and
`graph.microsoft.com:443` (`HTTPS_PROXY` is honoured; for a NetworkPolicy use an FQDN-aware policy or
allow 443 to the Internet; the chart needs no change). Set `interval` to an hour or more: `last_check_in`
changes at every device synchronisation. Laptops, desktops, phones and tablets are not rack equipment:
they are not listed as unplaced on the topology map, as rack candidates or in the fleet board
([ADR 0073](../adr/0073-end-user-devices-from-intune.md), [the module's README](../../internal/collect/intune/README.md)).
Synthesised fixtures only, never run against a real tenant.

A `kubemetrics` target reads one Kubernetes cluster through its kube-state-metrics series, for a
cluster trica has no Kubernetes API access to (dev and prod are otherwise known only through
Argo CD, which has no pods or nodes). It sends `GET <address>/api/v1/query` (instant queries)
for six metric families and nothing else, with basic authentication: the cluster, its nodes (each
linked to its server by SMBIOS UUID, as the `kubernetes` collector does), the namespaces, the pods
with their node, and the workload that controls each pod (deployment, statefulset, daemonset,
cronjob or job). It reads no manifest, no environment value and no container argument: the series
carry none. `options.cluster` must be the name the Argo CD view of the `kubernetes` collector
uses for the same cluster, so that both describe the same objects
([ADR 0070](../adr/0070-kubemetrics-collector.md), [the module's README](../../internal/collect/kubemetrics/README.md)).

```yaml
  - kind: kubemetrics
    name: prod
    address: https://metrics.example.org/inventory   # serves /api/v1/query
    username: trica
    password: file:/var/run/secrets/collect/prod/password
    options:
      cluster: prod                                  # required
      selector: job="monitoring-kube-state-metrics"  # optional
```

Recorded from one three-node k3s v1.31 cluster, never run against another distribution.

A `catalog` target reads the **application catalog**: the applications people declare, with their
owner (team or person), criticality, lifecycle, business domain, repository, dependencies, SaaS
vendor, components, and the instances no collector discovers (on a VM or a server designated by
name, serial or uuid). It reads a YAML file, every `*.yaml` of a directory (a ConfigMap mounted
with the chart's `collect.configMaps`, whose edits are picked up without a restart), or one https
URL with an optional read-only token (`password`, sent as a bearer token; redirects not followed).
Its values are **declared**: they complete the applications Kubernetes and Argo CD discover (same
names, one object) and rank below what is observed. A catalog that does not validate fails the run
and withdraws nothing; one that does is the whole of what it declares, so an application taken out
of it loses what it declared, and becomes absent if nothing else sees it
([ADR 0071](../adr/0071-application-catalog.md), [format and mapping](../../internal/collect/catalog/README.md)).

```yaml
  - kind: catalog
    name: main
    address: /etc/trica/collect/configmaps/trica-catalog    # or a file, or https://…/applications.yaml
    # password: file:/var/run/secrets/collect/git-token/token  # https only
    interval: 5m
```

Every run of a target ends in one health record on the board (`GET /api/v1/health/collection`):
the collector's own, or, when it returned an error, panicked or reported none, one made by the
runner (`collect.Failed` / `collect.Succeeded`). A failing target never stops the others, a run
that is still going is not started a second time (it is skipped and counted), and the first run
of each target waits a random fraction of its interval (10 % at most) so that a restart does not
hit every device at once.

A target removed from the file stays on the Collectors page as "reported" for as long as its row
exists on the health board: nothing is deleted (a source nobody runs any more is only silent).

## Platform tools as applications

The `kubernetes` collector files the Applications of `argocd_platform_projects` under one
application, `platform`. The option `platform_applications` maps the exact name of an Argo CD
Application, without its environment suffix, to an application of its own (no wildcard). See
[the module's README](../../internal/collect/kubernetes/README.md#platform-tools-as-applications).

## Namespaces as applications

A workload that no label and no Argo CD Application files belongs to no application. The
`kubernetes` option `namespace_applications` maps an exact namespace (no wildcard) to
`application` or `application/component` for those workloads only. See
[the module's README](../../internal/collect/kubernetes/README.md#namespaces-as-applications).

## Collector modules

Every collector is a module that describes itself ([ADR 0055](../adr/0055-collector-modules-describe-themselves.md)):
its package registers a `collect.Descriptor` together with its factory, `collect.Register(Descriptor,
New)`, and a descriptor that is incomplete stops the start. The API (`GET /api/v1/collectors`, see
[the API](api.md)) and the **Collectors** pages of the web UI ([UI](ui.md)) are built from the
descriptors, the targets file and the health board, so a module appears there with no change to
either. Nothing is stored: the view is computed at each request.

| Field | What it says |
|---|---|
| `Kind` | The source prefix (`arista`), `^[a-z][a-z0-9-]*$`; the `kind` of a target. |
| `Title`, `Vendors`, `Protocol` | What it is: "Arista EOS", "Arista Networks", "eAPI: JSON-RPC 2.0 over HTTP(S)". |
| `Summary` | One sentence, in English and French. |
| `Deployment` | `target` (a line of the targets file, run by the server or by `trica collector`) or `agent` (installed on the host it inventories: no target and no factory; the host agent is the module `agent`). |
| `Collects` | The object types it emits. Every fake run is checked against it (`collecttest.Run`). |
| `ReadOnly` | How read-only is enforced. |
| `Address`, `Username`, `Secret` | What a target's `address` takes; whether `username` and `password` are `required`, `optional` or `unused`, and what to put there. `password` is always a reference. |
| `Options` | The struct `DecodeOptions` decodes into. The option table is generated from its `yaml`, `doc`, `default` and `enum` tags, so it cannot drift from what the collector accepts. |
| `Tested`, `Evidence` | The equipment versions the fakes stand for, and whether they are `synthesised`, `recorded` or `field`, as the package's `testdata/README.md` says. This is the compatibility matrix of the roadmap. |
| `Docs` | The module's README, linked on GitHub (the tag of the build, else `main`). |

What the pages show of a target: its address (URL credentials cleaned), interval, timeout, routing
domain, TLS settings and options; a secret-kind option or one named like a secret shows as its
reference, never as a value. The username and the secret reference of a target are shown to an
administrator only; a plain password written in the file (which the runner refuses) shows as
`[redacted]`. A remote `trica collector` keeps its targets on its own host: the server sees only
its health and the interval and timeout each run declares, so its instances show as "reported",
with no configuration.

An instance is `ok` or `failing` after its last run, `pending` before its first, and `stale` when
it has been silent too long: the collector is not running, or what it sends does not arrive.

| Source | Stale when its last attempt is older than |
|---|---|
| A target of the server's targets file | three intervals plus a timeout |
| A source that declared its interval (a remote `trica collector`; any collector that sets `Health.Interval`) | the same, from what it declared, and never less than 15 minutes |
| A source that declared none (the host agent, an older collector, one that does not set it) | never |

A remote collector declares on every run, so upgrade the server first, then the collectors: an
older server ignores the two fields, and an older collector is never stale. A source that is
removed for good (a target taken out of a remote targets file, or renamed) keeps its health
record, and so stays stale until it is [retired](#retiring-a-source).

### Retiring a source

Once a source is gone for good, whoever has access to the database removes its health record:

```
trica source retire arista:sw-a1 --reason "switch replaced" --config /etc/trica/trica.yaml
```

It leaves the health board, the Collectors pages and the two `trica_source_*` metrics at once, so
its alert clears. No claim, relation or object changes: the inventory keeps what the source
reported, and its history.

The command refuses:

- a source that reported within the silence after which it is stale (the table above), or, when it
  declared no interval, within the last 24 hours;
- a target still listed in the server's `collect.targets_file`: take it out and restart the server
  first. A remote collector's targets file is not visible to the server: take the target out there
  and restart the collector, or it will report again;
- a source with no health record.

Each retirement is one `source.retire` entry of the audit log (actor `cli`, with the last health
record and the reason), committed with the removal. A source that reports again, after a
retirement made too early or a spool replayed late, gets a new record.

Retiring does not revoke the client certificate of the machine that reported: the command warns
when one is still valid for the source. For a machine that must no longer report, see
[revocation](transport.md).

### Adding a module

1. Create `internal/collect/<kind>` with a `var Descriptor = collect.Descriptor{...}` and
   `func init() { collect.Register(Descriptor, New) }`. Give every field of the `Options` struct
   a `yaml` tag and a `doc` tag (and `default` or `enum` where they apply).
2. Write its README (the descriptor's `Docs` must exist) and a `Fake*` with its `testdata/`
   directory and `testdata/README.md` (recorded or synthesised, from which version, what was
   anonymised); set `Evidence` accordingly.
3. Run the fake through `collecttest.Run`: it fails for a type missing from `Collects`.
4. Add one import line to `internal/collect/all/all.go`. `TestEveryModulePackageIsImported` fails
   when it is missing, and `TestEveryModuleIsDescribed` checks the descriptor, the README and the
   declared types.

Nothing else changes: the endpoints and the pages list the new module, its instances and their
health.

## Mode 1: in the server

```yaml
# trica.yaml
collect:
  targets_file: /etc/trica/collect/targets.yaml
```

The server loads the file at start (a file that does not parse stops the start) and runs the
targets as a component. Batches go to the reconcile engine in the same process, with the target's
source as author. Changes to the file need a restart.

With several replicas, **one collects at a time**: it holds a PostgreSQL advisory lock for as long
as it lives, the others retry every 15 seconds and take over when it stops or loses its database
connection. The devices must be reachable from the server's network; for those that are not, use
mode 2.

Chart: `collect.enabled`, `collect.targets` (or `collect.targetsConfigMap`), `collect.secrets`
(existing Secrets mounted under `/var/run/secrets/collect/<name>/`) and `collect.kubernetes.rbac`
(a read-only ClusterRole for an `in-cluster` kubernetes target: `get`, `list` and `watch` on what
the collector reads, no Secrets, no ConfigMaps; off by default; `rbac.argocd` adds a Role in
`rbac.argocdNamespace` to list Argo CD Applications, ADR 0069; `rbac.storage` adds the lists of
volume claims and storage classes the option `links_storage` needs, `rbac.nginx` the list of
VirtualServers the option `endpoints_nginx` needs, `rbac.networkPolicies` the list of
NetworkPolicies the option `links_network_policies` needs, and `rbac.cilium` the list of
CiliumNetworkPolicies the option `links_cilium` needs, ADR 0075). See
[`charts/trica/README.md`](../../charts/trica/README.md).

## Mode 2: a remote collector

`trica collector --config FILE` (or `TRICA_COLLECTOR_CONFIG`) runs the same targets next to the
equipment and sends the batches to the server over the mutual-TLS transport
([transport](transport.md), ADR 0008). The server needs `transport.addr`.

```yaml
# collector.yaml
server_url: https://trica.example.test:8443
server_name: trica.example.test       # optional, the name in the server certificate
ca_file: /etc/trica/ca.pem            # the server's ca.pem, handed over out of band
state_dir: /var/lib/trica-collector   # persistent
targets_file: /etc/trica/targets.yaml
flush_interval: 30s                   # how often spooled batches are resent
metrics_addr: ":9102"                 # optional
enrol_token_files:                    # only until a target has its certificate
  "arista:sw-a1": /run/secrets/enrol/arista-sw-a1
```

- **One identity per target.** A client certificate is bound to a source, and a collector's
  source is `<kind>:<name>`, so each target is enrolled on its own: its own one-time token
  (`enrol_token_files`, a file reference, never a value in the configuration), certificate and
  key in `state_dir/<kind>_<name>/` (key 0600), and its own spool there. After the certificate
  exists the token file can be removed. A target without a token and without a certificate
  delivers nothing. The collector asks for its own target's name, so the token of another target
  is refused and not consumed.
- **No loss when the server is away.** A batch the server could not take is spooled on disk and
  resent every `flush_interval`; the spool is bounded and drops the oldest batch when full.
- Credentials of the equipment are file or environment references, exactly as in mode 1.
- Renewal, a full spool, a cut and a refused batch are tested on the transport client the
  collector uses ([transport](transport.md)), not on a collector left running for days.

### A certificate that expired or was revoked

Certificates live 7 days and are renewed by themselves. Run the server commands next to the
server, with its configuration:

```bash
trica enrol list --binding arista:sw-a1 --all            # expiry and revocation
trica enrol revoke --binding arista:sw-a1 --reason lost  # shut a collector out
trica enrol create --binding arista:sw-a1 --ttl 24h      # a new token, on stdout
```

- **Expired during a cut.** The spool keeps the batches. Write a new token in the target's
  `enrol_token_files` file: at its next attempt (`flush_interval`) the collector enrols again,
  logs `certificate had expired: enrolled again with the enrolment token` and delivers the spool.
  No restart and no file to remove. The token it used the first time is refused by the server.
  In Kubernetes, mount the token Secret without `subPath`, or the file never changes.
- **Revoked, or issued for the wrong target.** The certificate is still valid, so the collector
  does not replace it. Write a new token in the file, then run, where the collector runs:

```bash
trica collector reset-identity --config /etc/trica/collector.yaml --target arista:sw-a1
```

  It removes `identity.pem` of that target, never the spool, and refuses if there is no token to
  enrol with. **Restart the collector** afterwards: it reads the identity at start. The image has
  no shell; run the binary itself (`/usr/local/bin/trica`, for example with `kubectl exec`).

A class token (`--prefix`, [ADR 0035](../adr/0035-class-enrolment-tokens.md)) is not consumed:
while one stays mounted and valid, it enrols an expired target again each time. Prefer one-time
tokens here, and revoke class tokens after use.

### On Kubernetes

The chart's `remoteCollector` block runs `trica collector` as a Deployment of its own, in the
release of the server or, with `server.enabled: false`, alone in another cluster
([example](../../charts/trica/examples/remote-collector.yaml); every key is in the
[chart README](../../charts/trica/README.md#remote-collector)). The server side needs
`transport.enabled` and a route from the collector to its transport port that does not terminate
TLS.

1. Print the server's CA certificate (public) and put it in a ConfigMap where the collector runs:

   ```bash
   kubectl exec deploy/trica -- trica enrol ca --config /etc/trica/trica.yaml > ca.pem
   kubectl create configmap trica-transport-ca --from-file=ca.pem
   ```

2. Create one token per target on the server and store them as keys of a Secret where the
   collector runs, the key being `<kind>_<name>`:

   ```bash
   kubectl exec deploy/trica -- trica enrol create --config /etc/trica/trica.yaml \
     --binding arista:sw-a1 --ttl 24h > arista_sw-a1
   kubectl create secret generic trica-enrol --from-file=arista_sw-a1
   ```

3. Set `remoteCollector.serverUrl`, `ca.existingConfigMap`, `enrolment.existingSecret` and the
   targets. When `serverUrl` is an address, `serverName` is one of the server's `transport.hosts`.

For an `in-cluster` kubernetes target, `remoteCollector.kubernetes.rbac` grants the same read-only
ClusterRole as `collect.kubernetes.rbac`, bound to the collector's own service account, with the
same flags, all off by default: `rbac.argocd` and `rbac.argocdNamespace` (ADR 0069), `rbac.storage`
for the option `links_storage`, `rbac.nginx` for `endpoints_nginx`, `rbac.networkPolicies` for
`links_network_policies` and `rbac.cilium` for `links_cilium` (ADR 0075).

Once every target has its certificate (`trica_collector_sent_batches_total` counts for each) the
token Secret can be deleted. The state volume is what must be kept. A target added later needs
its own token.

## Metrics

Mode 1 serves them on the server's `/metrics`, mode 2 on `metrics_addr`. Labels `collector` and
`target`.

| Metric | Meaning |
|---|---|
| `trica_collect_runs_total` | Runs finished, successful or not. |
| `trica_collect_failures_total` | Runs that failed. Alert on its rate. |
| `trica_collect_skipped_total` | Runs not started because the previous one was still going: the interval is shorter than a run. |
| `trica_collect_duration_seconds` | Duration of a run (histogram). |
| `trica_collect_last_success_timestamp_seconds` | When the target last succeeded. Alert on `time() - ...`. |
| `trica_collector_spooled_batches` | Mode 2, label `source`: batches waiting for the server. |
| `trica_collector_sent_batches_total` | Mode 2: batches the server accepted. |
| `trica_collector_dropped_batches_total` | Mode 2: batches lost to a full spool. |
| `trica_collector_rejected_batches_total` | Mode 2: spooled batches lost because the server refused them on resend (4xx other than 401, 408, 429). |

The server also exposes, on its own `/metrics` and for every source that has a health record,
remote ones included, with the label `source` (`<kind>:<name>`):

| Metric | Meaning |
|---|---|
| `trica_source_last_attempt_age_seconds` | Seconds since the last run the source reported. |
| `trica_source_stale_after_seconds` | The threshold above; absent for a source that is never stale. |

A silent target is `trica_source_last_attempt_age_seconds > trica_source_stale_after_seconds`.
The series of a [retired](#retiring-a-source) source disappear.

Alert on that rather than on a collector's own metrics, which may not be scraped once its link is
down. The values are read from the database, so every replica exposes the same ones: aggregate
with `max by (source)`.

Logs are JSON with the keys `source`, `collector` and `target`; they never contain a credential.
