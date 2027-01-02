# Server configuration

`trica server --config FILE` reads a YAML file; unknown keys are rejected. Environment
variables override it. `TRICA_CONFIG` names the file when `--config` is not given.

| Key | Environment | Default | Meaning |
|---|---|---|---|
| `database.url_file` | `TRICA_DATABASE_URL` (the URL itself, takes precedence) | none, required | File holding the PostgreSQL URL, typically a mounted Secret. The URL is never logged. |
| `role` | | `full` | `full`, or `portal`: the [portal role](security.md#the-portal-role), the portal listener and nothing of the server besides probes and metrics on `http.addr` (ADR 0080). `portal` needs `http.portal_addr`, refuses `transport`, `collect.targets_file`, `live` and `migrate_on_start: true`. Chart: `portal.deployment.enabled`. |
| `http.addr` | `TRICA_HTTP_ADDR` | `:8080` | Listen address. |
| `http.portal_addr` | | none (no portal listener) | Listen address of the [portal listener](security.md#the-portal-listener), a port apart from `http.addr`, that serves the portal only (ADR 0079). Needs `auth.oidc`. Chart: `portal.enabled`. |
| `http.portal_inventory` | | absent (the inventory is not served on the portal listener) | Opens the reading of the inventory on the portal listener, behind sign-in, the `read` role and a strong proof (ADR 0085). Needs `http.portal_addr` and `auth.oidc.interactive_clients`. `claim`: `acr` (a string) or `amr` (a list), read from the access token; `values`: the accepted values, one is enough; `max_age`: when set, `auth_time` must be present and not older; `max_token_lifetime` (default `15m`, at most `1h`): a token that lives longer, or has no `iat`, is refused; `rate_limit.per_person` (default `rate: 1`, `burst: 30`) and `rate_limit.per_address` (`rate: 3`, `burst: 60`): buckets of search, the lists of objects and relations, and impact; `max_page` (default `100`): cap of `limit`. Set `http.trusted_proxies`, or the address bucket is the proxy's. An invalid section stops the start. |
| `http.shutdown_timeout` | | `20s` | Grace period for in-flight requests on SIGTERM. |
| `http.trusted_proxies` | | `[]` | CIDR ranges of the reverse proxies in front of the server. Only a request coming from one of them has its `X-Forwarded-For` believed, for the rate limiter and the audit log ([client address](security.md#client-address-behind-a-proxy)). A value that is not a CIDR range stops the start. |
| `log_level` | `TRICA_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. Logs are JSON on stderr. |
| `migrate_on_start` | | `true` (`false` in the portal role) | Apply pending migrations before serving, under an advisory lock (ADR 0014). |
| `sweep_interval` | | `1m` | How often unseen objects are marked absent. |
| `schema_overlays` | | `[]` | YAML files with custom types, attributes and relations merged over the built-in schema (ADR 0003). A broken overlay stops the start. |
| `policy.priorities` | | `[]` | Per-attribute source priorities (ADR 0004). Built in, below any configured rule: a person (`user:*`) outranks other sources on `name` of places (ADR 0067). |
| `policy.propose` | | `[]` | Source globs whose batches wait for approval, e.g. `mcp:*`, `deduce:*` (ADR 0009). |
| `policy.absent_after` | | `30m` | How long an observed object may go unseen before it is marked absent, once its sources have run since (ADR 0007). |
| `policy.confirm_every` | | `absent_after`/3 | How often an unchanged object, claim or relation claim has its `last_seen` moved forward. Each move is an UPDATE and so WAL; capped at half of `absent_after`. |
| `policy.source_silent_after` | | `168h` | How long a source that has stopped succeeding keeps the objects it claims from being marked absent (ADR 0007). |

### Authentication and limits

There is no anonymous mode: the API and the MCP server refuse a request without a valid
bearer credential (an API token `trica_<id>_<secret>`, or an OIDC JWT when `auth.oidc` is set).
Secrets are never keys of this file: the database URL is a file reference, and the OIDC client
secret does not exist (the UI is a public PKCE client).

| Key | Environment | Default | Meaning |
|---|---|---|---|
| `auth.oidc.issuer` | `TRICA_OIDC_ISSUER` | none (OIDC off) | Issuer of the identity provider; `https` required, discovery runs at start; an issuer that does not answer is retried on use (JWTs get a 503 meanwhile, API tokens work), a discovery document that contradicts the configuration stops the start ([ADR 0031](../adr/0031-oidc-issuer-down-at-start.md)). |
| `auth.oidc.audience` | | none, required with `auth.oidc` | Accepted audiences. |
| `auth.oidc.groups_claim` | | `groups` | Claim listing the user's groups. |
| `auth.oidc.interactive_clients` | | none | Client ids people sign in to by hand, normally `web.oidc.client_id`. Only their tokens can count as a person ([security](security.md#a-person-or-a-program)). With at least one, ID tokens are refused, and `web.oidc.bearer: id_token` stops the start. |
| `auth.human_only_decisions` | | `false` | Only a person decides inventory proposals: approving or rejecting one with an API token, or a token that is not [interactive](security.md#a-person-or-a-program), gets a 403 `human-only`, whatever its rights. Needs `auth.oidc.interactive_clients`, or the server does not start ([ADR 0009](../adr/0009-mcp-writes-are-proposals.md)). |
| `auth.policy_file` | | built-in `viewer` / `operator` / `admin` | RBAC policy file (roles and group mappings, unknown keys rejected). |
| `auth.group_roles` | | `{}` | Group to roles, merged over the policy. A role that does not exist stops the start. |
| `auth.rate_limit.rate` / `burst` | | `20` / `60` | Requests per second and burst, per principal (per client address before authentication, see `http.trusted_proxies`), shared by the API and the MCP server; over it, a 429. |
| `audit.rate_limited_every` | | `1m` | Sampling period of the audit log: a principal's 429 is recorded once per period; a request that did not authenticate (401, 403, 429) once per status, client address (IPv6: /64) and period, and at most 20 such entries per period, all addresses together. The next entry counts the others in `details.suppressed` and `details.suppressed_over_cap` ([ADR 0034](../adr/0034-refusals-audit-and-head-anchor.md)). |
| `audit.anchor_interval` | | `5m` | How often each replica logs the head of the audit chain (`audit chain head`, `head_id`, `head_hash`) and publishes `trica_audit_head_id`. An entry anchored at the previous read that is gone or changed is logged as an error and counted in `trica_audit_head_regressions_total`. |

### Components

| Key | Environment | Default | Meaning |
|---|---|---|---|
| `mcp.disabled` | | `false` | Leave `/mcp` unmounted. |
| `mcp.graph_refresh` | | `1m` | The dependency graph, read by the MCP graph tools and by the topology map (`GET /topology/map`, also with `mcp.disabled`), is rebuilt on the next read after a commit, made by this server or announced by another replica on the `trica_changes` channel (ADR 0032); and at most this late after a commit whose notification was lost (a listener reconnecting, a pooler in transaction mode). |
| `mcp.disable_localhost_protection` | | `false` | Accept loopback `Host` headers behind a same-host proxy. |
| `mcp.audiences` | | none | Token audiences accepted on `/mcp` and `/mcp/desk` only, besides `auth.oidc.audience`: that of the tokens an assistant obtains for a person. The REST API refuses them, and they never count as a person at a keyboard. None may be in `auth.oidc.audience` (ADR 0083). |
| `deduce.disabled` | | `false` | Stop the cabling deducer. |
| `deduce.interval` | | `5m` | Time between deduction passes; one replica deduces at a time. Also the time between device type library passes. |
| `web.disabled` | | `false` | Leave `/` unmounted. |
| `web.oidc.client_id` | | none | Public client of the UI; with `issuer` (defaults to `auth.oidc.issuer`), `scopes` and `bearer` (`access_token` or `id_token`), enables "Sign in with SSO" in the browser. |
| `web.theme.builtin` | | none (the built-in `default`) | The look of the console: a theme shipped in the binary, `default` or `flat` ([themes](themes.md), ADR 0054). Exclusive with `path`; an unknown name stops the start. Chart: `theme.builtin`. |
| `web.theme.path` | | none | A theme archive (`.zip`) or a directory with the same layout, for instance a mounted ConfigMap. Must exist at start; read again every `reload`. A theme that fails validation is logged and counted, and the previous one (at start, the built-in `default`) stays. Chart: `theme.existingConfigMap`. |
| `web.theme.url` | | none | An `https` address of a theme zip, fetched once, checked against `sha256` and kept in the database. Exclusive with `builtin` and `path`; needs `sha256`. Chart: `theme.url`. |
| `web.theme.sha256` | | none | The SHA-256 (64 hex digits) the download at `url` must have; mandatory with `url`, refused without it. Chart: `theme.sha256`. |
| `web.theme.locked` | | `false` | The configured theme always wins: an administrator cannot choose another one in the console (API 409). Needs a source. Chart: `theme.locked`. |
| `web.theme.reload` | | `1m` | How often `path` is read again, and how often the database is read for a theme another replica selected. Not negative. |
| `desk` | | none (no service desk) | Turns the service desk on ([ADR 0074](../adr/0074-service-desk-module.md)). Needs `auth.oidc.interactive_clients`, or the server does not start. |
| `desk.definitions_dir` | | none | Directory of request types, groups and catalogues ([format](desk-definitions.md)). Read when the server starts: it is activated if it is valid and its `revision` is higher than the one in the database; otherwise what is in force stays and the server runs on. Metrics: `trica_desk_definitions_revision`, `trica_desk_definitions_refused_total{reason}` (`invalid`, `stale`, `conflict`). |
| `desk.public_url` | | none, required with `desk.notify.smtp` | `http(s)` address of the portal: the links of mails are built from it. |
| `desk.console_url` | | none | Address of the console. Not used yet. |
| `desk.notify.smtp` | | none (no mail) | Mail server: `host`, `port` (587; 465 with `tls: tls`), `tls` (`starttls`, the default and required of the server, `tls`, or `none`), `ca_file`, `from`, `username` and `password` (a `file:` or `env:` reference, never the value; with the chart, a Secret of `desk.secrets`). Mails are plain text with a link and never the text of a ticket ([ADR 0082](../adr/0082-desk-outbox-mail-and-timers.md)). |
| `desk.notify.locales` | | `[en]` | Languages of a mail, `en` or `fr`: the subject in the first, the body in each. |
| `desk.notify.admins` | | none | Addresses of the desk administrators: told of a request nobody can approve and of a change of the approval groups. |
| `desk.webhooks` | | none | List of destinations told that a ticket reached a phase ([desk webhooks](#desk-webhooks)). Needs `desk.public_url`. |
| `desk.secrets` | | none | Credential references of providers. Their content is not checked yet. Never put a secret in the configuration. |
| `collect.targets_file` | | none (no collector runs) | Targets the server collects from, on schedule, one replica at a time ([collectors](collectors.md), ADR 0026). A file that does not parse stops the start. |
| `devicetypes.extra_dir` | `TRICA_DEVICETYPES_EXTRA_DIR` | none (embedded library only) | Directory of your own device models and face images, laid out like the library (`<Vendor>/*.yaml`, `elevation-images/<manufacturer>/<slug>.<front\|rear>.<png\|jpg\|jpeg\|webp>`), read at start over the embedded library: a model with an embedded slug replaces it, an image replaces the embedded one ([device types](devicetypes.md#your-own-models-and-images), ADR 0042). Not a directory: the start is refused. An invalid file inside: the library is not loaded, the server runs. Chart: `deviceTypes.existingClaim`. |
| `transport.addr` | `TRICA_TRANSPORT_ADDR` | none (transport off) | Listen address of the mutual-TLS endpoint, a port apart from `http.addr` (ADR 0025). |
| `transport.ca_dir` | | none, required with `transport.addr` | Directory holding `ca.pem` and `ca-key.pem`, created on first start. Mount a persistent volume: losing the CA un-enrols every agent. |
| `transport.hosts` | | none, required with `transport.addr` | Names and IPs of the server certificate: what agents dial. |
| `transport.cert_ttl` | | `168h` | Validity of agent certificates. |
| `transport.server_cert_ttl` | | `2160h` | Validity of the server certificate; a new one is presented from the next handshake on after two thirds of it, without closing the listener or the open connections. A failed renewal is logged and retried within a minute. |

The device type library (ADR 0020) is matched against the devices at start, after the
migrations, then every `deduce.interval` (also when the deducer is disabled), so a device
discovered later gets its device type without a restart; a failed pass is logged, retried at the
next tick, and does not stop the server.

### Desk webhooks

Each entry of `desk.webhooks`:

| Key | Default | Meaning |
|---|---|---|
| `name` | required | Unique: lower-case letters, digits, `-`, `_`. |
| `url` | required | `https` only, without credentials. Redirects are not followed. |
| `auth` | required | `bearer`: the secret is sent as `Bearer <secret>`. `hmac`: `sha256=<hex HMAC-SHA256 of the raw body, keyed by the secret>`. |
| `secret` | required | `file:` or `env:` reference, read at each delivery (with the chart, a Secret of `desk.secrets`). |
| `header` | `Authorization` (bearer), `X-Signature-256` (hmac) | Header that carries the proof. |
| `events` | all | Phases: `created`, `approved`, `reopened`, `resolved`, `rejected`, `cancelled`, `closed`. |
| `kinds` / `types` | all | Ticket kinds (`request`, `incident`) and request type keys. |
| `ca_file` | system | Authorities of the receiver's certificate. |

The request is a `POST` of JSON with `Content-Type: application/json`, `User-Agent: trica-desk` and
`Idempotency-Key` (the same, with the same body, at every attempt). It holds identifiers only:

```json
{"id":"42","occurred_at":"2026-01-05T09:30:00Z","event":"ticket.approved","phase":"approved",
 "run_key":"REQ-000123:approved",
 "ticket":{"key":"REQ-000123","kind":"request","type":"standard-hardware","state":"open","version":3,
  "url":"https://desk.example.com/portal/tickets/REQ-000123"}}
```

Anything but a 2xx is tried again (after 1 minute, then four times longer, 6 hours at most, 8
attempts). A 401, 404, 409 or 422 is also mailed to `desk.notify.admins`, once a day for each
destination. There is no timestamp in the signature: a receiver drops what it already has by
`Idempotency-Key`.

### Live topology overlay

Optional, and off unless the file has a `live` block. With it, the server reads link throughput
and state from a Prometheus-compatible query endpoint (Prometheus, VictoriaMetrics, Thanos,
Mimir: anything serving `/api/v1/query`) and serves them, joined to the inventory's interfaces, at
`GET /api/v1/topology/live` ([API](api.md), [ADR 0041](../adr/0041-live-topology-overlay.md)).
Without the block, that endpoint answers `enabled: false` and the UI draws the inventory only.
The browser never contacts the endpoint; the queries are built by the server from the names
below and nothing else, and no measurement is written to the inventory.

| Key | Default | Meaning |
|---|---|---|
| `live.url` | none, required | Base URL of the Prometheus HTTP API, `http` or `https`; the server queries `<url>/api/v1/query`. A path prefix is kept (`https://metrics.example.net/select/0/prometheus` for a VictoriaMetrics cluster, a reverse-proxy prefix). No credentials, query or fragment in it. |
| `live.username` / `live.password` | none (no authentication) | HTTP basic authentication. The password is a reference, `file:/path` or `env:NAME`, read at each query; a plain value stops the start. |
| `live.bearer_token` | none | A reference to a bearer token, for an endpoint behind a token-checking proxy. Not combined with basic authentication. |
| `live.refresh` | `30s` | How long one measurement set is served to every caller before the endpoint is queried again (at least `5s`). A failing endpoint is also retried at most once per period. |
| `live.timeout` | `5s` | Bound of one query. |
| `live.rate_window` | `2m` | Range of `rate()` over the counters, whole seconds, at least `30s`; it should cover at least two scrape intervals. |
| `live.tls.ca_file` / `insecure` / `min_version` | system roots, verified, TLS 1.2 | Verification of the endpoint, as for a collector target. |
| `live.sources` | none, at least one | The exporters to read. Order matters: when two sources measure one interface, the first one wins. |
| `live.sources[].kind` | none, required | `arista`, `mikrotik`, `pfsense`, `node` (defaults below) or `generic` (no defaults: metrics and labels required). |
| `live.sources[].name` | the kind | Name shown in the answer and in the metrics; unique; letters, digits, `_`, `-`. |
| `live.sources[].metrics.rx` / `tx` | the kind's | Counters of received and sent bytes (or bits, see `unit`). The server asks `rate(<metric>{<matchers>}[<rate_window>])`. `-` disables one. |
| `live.sources[].metrics.oper` | the kind's | Gauge, `1` when the link is up, `0` when it is down. The server asks `<metric>{<matchers>}`. `-` disables it. |
| `live.sources[].labels.device` | the kind's | Labels naming the device, tried in order. A value is matched against the device's `mgmt_ip`, `bmc_ip`, `primary_ip` and `name`: an address with or without a port (`192.0.2.11:9100`, `[2001:db8::1]:9100`, a URL), or a name, case-insensitive, fully qualified or not (`SRV-01.example.net` meets `srv-01`). A key two devices share is ignored. |
| `live.sources[].labels.interface` | the kind's | Label naming the interface; compared case-insensitively, with the EOS abbreviations expanded (`Et1` meets `Ethernet1`, `Po10` meets `Port-Channel10`). |
| `live.sources[].matchers` | none | Label equalities added to every query of the source (`{job: arista-exporter}`); values are quoted by the server. |
| `live.sources[].exclude_interfaces` | the kind's | Regular expression (Go syntax); series whose interface matches it are ignored. `-` excludes nothing. |
| `live.sources[].unit` | `bytes` | `bytes` (multiplied by 8) or `bits`. |

The defaults of each kind are the exporters' own names; they assume nothing about how the metrics
are scraped, relabelled or stored:

| Kind | rx / tx | oper | Device labels | Interface label | Excluded |
|---|---|---|---|---|---|
| `arista` | `arista_port_inOctets` / `arista_port_outOctets` | `arista_l2_up` | `device`, `instance` | `exported_device` | |
| `mikrotik` (mktxp) | `mktxp_interface_rx_byte_total` / `mktxp_interface_tx_byte_total` | `mktxp_interface_running` | `routerboard_address`, `routerboard_name` | `name` | |
| `pfsense` | `pfsense_interface_in_bytes` / `pfsense_interface_out_bytes` | `pfsense_interface_up` | `host`, `instance` | `hwif` | |
| `node` (node-exporter) | `node_network_receive_bytes_total` / `node_network_transmit_bytes_total` | `node_network_up` | `node`, `instance` | `device` | `^(lo\|veth.*\|lxc.*\|cilium.*)$` |

An example with placeholder values (none of them is a default):

```yaml
live:
  url: https://metrics.example.net/prometheus
  username: trica-reader
  password: file:/run/secrets/live/password
  refresh: 30s
  timeout: 5s
  rate_window: 2m
  tls: {ca_file: /etc/trica/metrics-ca.pem}
  sources:
    - kind: arista
      matchers: {job: arista-exporter}
    - kind: mikrotik
    - kind: pfsense
      labels: {device: [instance]}
    - kind: node
      exclude_interfaces: '^(lo|veth.*|docker.*|br-.*)$'
    # Any other exporter, here SNMP interface counters, by explicit names.
    - kind: generic
      name: snmp
      metrics: {rx: ifHCInOctets, tx: ifHCOutOctets, oper: "-"}
      labels: {device: [instance], interface: ifName}
      matchers: {job: snmp}
```

The server publishes `trica_live_upstream_queries_total{source,outcome}`,
`trica_live_upstream_query_duration_seconds`, `trica_live_refreshes_total{outcome}` and
`trica_live_series{source,state="matched|unmatched"}` on `/metrics`: a source whose series are all
`unmatched` names devices or ports the inventory does not know under those labels. The answer's
`sources` gives the same counts to a caller who reads every interface.

With the Helm chart, the block is `live.config` (checked by the chart's values schema), enabled by
`live.enabled`, its credentials mounted from the Secrets listed in `live.secrets` at
`/var/run/secrets/live/<secret>/<key>` ([chart README](../../charts/trica/README.md#live-topology)).

## Endpoints

| Path | Purpose |
|---|---|
| `GET /healthz` | Liveness: the process serves HTTP. Does not touch the database. |
| `GET /readyz` | Readiness: started and the database answers within 2 s. |
| `GET /metrics` | Prometheus metrics: `trica_build_info`, `trica_absence_sweeps_total`, `trica_absence_sweep_errors_total`, `trica_objects_marked_absent_total`, `trica_deduce_runs_total`, `trica_deduce_errors_total`, `trica_deduce_skipped_total`, `trica_deduce_cables`, `trica_deduce_findings`, `trica_deduce_last_success_timestamp_seconds`, `trica_deduce_duration_seconds`, `trica_audit_head_id`, `trica_audit_head_regressions_total`, `trica_audit_anchor_errors_total`, `trica_audit_anchor_last_success_timestamp_seconds`, `trica_audit_anonymous_refusals_total` (when the API or MCP is served), Go and process collectors. |
| `/api/v1/` | The REST API ([reference](api.md)). Bearer token or OIDC JWT. |
| `/mcp` | The MCP server, streamable HTTP ([reference](mcp.md)). Bearer token or OIDC JWT. |
| `/` | The web UI, served from the binary when built with the `webui` tag; otherwise a placeholder page says so. `/ui-config.json` tells the browser how to sign in. |
| `transport.addr` | Separate listener, mutual TLS: `POST /v1/enrol`, `/v1/renew`, `/v1/batches` ([reference](transport.md)). |

## Commands

| Command | Effect |
|---|---|
| `trica server` | Serve. Stops gracefully on SIGTERM or SIGINT; stops with an error if a component fails. |
| `trica migrate up` | Apply pending migrations. |
| `trica migrate down` | Roll back the latest migration only. |
| `trica migrate status` | Print the schema version. |
| `trica token create --name N --owner SUBJECT --roles R1,R2 --scopes read\|write\|admin [--types …] [--sites …] [--source kind:name] [--expires 720h]` | Create an API token; the token is the only thing on stdout, shown once, the metadata goes to stderr. Roles must exist in the configured policy ([security](security.md#minting-the-first-token)). |
| `trica token list` | List the tokens (id, name, owner, roles, scopes, restrictions, dates). Never a secret or a hash; revoked tokens stay listed. |
| `trica token revoke --id N` | Revoke a token at once; the row is kept. |
| `trica enrol create --binding KIND:NAME \| --prefix KIND [--ttl 24h]` | Create a one-time enrolment token, or with `--prefix` a class token that enrols each name under the prefix once (ADR 0035), for an agent or collector ([transport](transport.md)); prints it once on stdout, and its id and where the CA certificate is on stderr. |
| `trica enrol revoke --id HEX` | End an enrolment token now, by the id printed at its creation. Certificates already issued stay valid. |
| `trica source retire KIND:NAME [--reason TEXT]` | Remove the health record of a source that is gone for good, so it stops being stale; audited ([collectors](collectors.md#retiring-a-source)). |
| `trica version` | Print the version. |

`token`, `enrol` and `source` take `--config` (or `TRICA_CONFIG`) and read the database URL like `migrate`
(`TRICA_DATABASE_URL`, else `database.url_file`). The schema must be migrated: start the server
once, or run `trica migrate up`.
