# ADR-0080: The portal can run in a process of its own, the portal role

- **Status**: accepted (2026-12)
- **Concerns**: `internal/server` (configuration, lifecycle), `internal/wiring`, `charts/trica/`, ADR 0025, ADR 0079

## Context

The portal listener (ADR 0079) narrows what a request can reach. The process behind it is
still the server: it holds the private key of the transport CA, the credentials of every
collector and of the live layer, perhaps a service account token, and runs collection and
background work. Whoever takes that process over through the public portal holds all of it.

## Decision

- **A role in the configuration**: `role: full` (the default) or `role: portal`. A key, not a
  flag or a command: it is read by the same strict parser, and the chart writes it.
- **In the portal role** the components are a list of their own (`portalComponents`): the
  portal listener, and the theme its pages are drawn with. No API, MCP or web UI on the main
  listener, no transport, collection, live layer, deducer, device type sync, graph refresh,
  audit anchor, absence sweep nor rewrite of display names. A component added to the server
  is not in the portal role until somebody adds it to that list.
- **Probes and metrics stay on `http.addr`**, which serves nothing else in this role. The
  kubelet needs a port; the portal port must not be it, so that what the proxy publishes has
  no probe nor metric (ADR 0079). The chart puts `http.addr` in no Service and in no
  NetworkPolicy rule.
- **Refused, not ignored**: a portal role given a `transport` block (or
  `TRICA_TRANSPORT_ADDR`), `collect.targets_file`, `live` or `migrate_on_start: true` does
  not start. A deployment that hands the portal a CA or a collector credential has mounted
  it, and must learn it. A configuration file cannot be shared as is between the two roles;
  the chart writes one for each. Keys that bring no secret (`mcp`, `deduce`,
  `devicetypes`, `policy`) are ignored.
- **No migration**: the portal role changes no schema. `/readyz` answers 503 until the schema
  is at least the one the binary knows, read with a plain query. On an upgrade the previous
  portal pods keep serving until the full role has migrated.
- **The chart** (`portal.deployment.enabled`, off by default) renders a Deployment,
  ServiceAccount without a token, ConfigMap, Service and NetworkPolicy of their own. The
  portal's configuration is built from a list of the blocks it takes (`auth`, `web`, `audit`,
  `log_level`, the desk's definitions and addresses), and its pod mounts the configuration,
  the database URL, the theme ConfigMap if any, and `/tmp`. Its pods have their own `name`
  label, so the server's Service, NetworkPolicy and ServiceMonitor do not select them, and
  their own annotations, as an annotation may inject secrets. The server's Deployment then
  opens no portal listener.

## Consequences

- A portal taken over holds no CA key, no collector or live credential and no cluster token.
- **It still holds the database URL**, the same one as the server. With it one reads the
  whole inventory and writes anything, including an enrolment token that the server's
  transport would then honour. This is a smaller prize, not a boundary around the data. A
  database role limited to what the portal needs is not provided.
- What a desk route needs later (a definition file, a secret) must be given to the portal's
  Deployment and configuration by name.
- The portal's metrics are not scraped: the ServiceMonitor covers the server only.
- One more thing to run; an installation that leaves it off is unchanged.

## Alternatives

- **A flag (`server --portal-only`)**: a second way to configure, which the file would not show.
- **A second binary**: the same code, to build, sign and publish twice.
- **Ignoring the blocks of collection**: a mounted CA key would go unnoticed.
- **Probes on the portal port**: publishes them, or needs the gate to tell the kubelet from
  a visitor.
