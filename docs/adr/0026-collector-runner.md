# ADR-0026: Collectors run from one scheduler, in the server or as a remote collector

- **Status**: accepted (2026-10)
- **Concerns**: `internal/collect/runner` and `internal/collect/all` (new), `internal/wiring`,
  `internal/server` (configuration), `cmd/trica`, `charts/trica`. Builds on ADR 0005, 0008, 0014,
  0025.

## Context

Six collectors existed (Arista, Kubernetes, MAAS, MikroTik, pfSense, Redfish), each tested against
its fake, and none ran: nothing read a list of targets, built the collectors, called them on a
schedule or handed their batches to the engine. The transport client existed too, and nothing
used it.

## Decision

**One scheduler, `internal/collect/runner`, whatever the emitter.** It reads a targets file (the
format `collect.Target` already decodes), builds each collector with `collect.New`, and runs each
target every `Target.EffectiveInterval()` under `collect.Context`. The emitter is the only thing
that differs between modes: in the server it submits to the reconcile engine in-process, in a
remote collector it sends through `uplink.Client`. A collector therefore behaves the same in
both, and only `internal/reconcile` writes the inventory in both.

**A run never leaves the board silent.** Collectors already emit `collect.Failed` or
`collect.Succeeded` batches. The runner adds the cases where they cannot: an error returned
without a failed record, a panic (recovered, one target only), a collector that reports nothing,
a batch the emitter refused. Each ends in a health record and in the failure metric. A panic
that is not recovered would stop every target of the process, which is why it is contained per
run.

**A run that is still going is skipped, not queued.** Queuing would make a slow device accumulate
runs and hit it harder exactly when it is struggling. The skip is logged and counted
(`trica_collect_skipped_total`). **Jitter**: the first run of each target waits a random part of
its interval (10 % by default), and each following wait is drawn the same way, so a restart does
not fire every target at once and targets do not stay in lockstep.

**In the server, one replica collects.** The component is mounted only when
`collect.targets_file` is set. The server may have several replicas (ADR 0014) and each device
must be polled once per interval, so the component takes a PostgreSQL session advisory lock
(key 7426204, next to audit 7426202 and deduce 7426203) on a connection it keeps; the others
retry every 15 seconds. If the connection is lost the runner is cancelled, since the lock is
gone with the session, and the component competes again. A targets file that does not parse
stops the start: a deployment that discovers nothing in silence is worse than one that does not
start.

**Remote: one identity per target.** A client certificate is bound to a binding and the transport
accepts a batch whose source equals the binding or starts with `binding + ":"` (ADR 0008). A
collector's source is `<kind>:<name>` (the health board's key), so one certificate cannot carry
two targets of different names. The remote collector therefore enrols and keeps state per target
(`state_dir/<kind>_<name>/`). The alternative, changing the binding rule to allow a wildcard per
site, widens what a stolen certificate can write; it is not done here (see Consequences).

**Secrets stay references.** The targets file holds `file:` and `env:` references only; a plain
password is refused at load and never echoed. In Kubernetes, existing Secrets are mounted and
referenced by path. The chart's optional ClusterRole for an in-cluster Kubernetes target grants
`get`, `list` and `watch` on exactly what the collector reads, with no Secrets or ConfigMaps,
and is off by default; the service account token is mounted only when it is on.

**Amendment (2026-12): an expired identity enrols again.** A remote collector cut off for longer
than its certificate's life can no longer renew, and in a distroless image nobody can remove
`identity.pem`. It therefore enrols again by itself, under three conditions: the certificate has
expired, the renewal got no usable certificate, and the server accepts the token mounted for that
target. The server alone decides whether a token is used up (`used_at`, in the enrolment
transaction), so a consumed one-time token can never mint a second certificate, whatever the
client remembers. The collector asks for its target's name, so another target's token is refused
unconsumed. A certificate still valid is never replaced, revoked or not: an automatic
re-enrolment would let a token left on the machine undo a revocation. That case, rare and
deliberate, is `trica collector reset-identity` followed by a restart. A class token
(ADR 0035) is not consumed and re-enrols an expired or never-held name by design; revoke it to
stop that. The agent keeps its behaviour.

## Consequences

- A remote site with many devices needs one enrolment token per target. Each is minted with
  `trica enrol create --binding <kind>:<name>`, and a per-site prefix
  binding would remove the multiplication at the price of a wider certificate. A later ADR.
- The targets file is read at start; changing it needs a restart.
- Collection pauses for up to the retry period when the collecting replica dies.
- An interval shorter than a run is not an error, it shows as skips; the operator lengthens it.

## Amendment (2026-12-23): the chart runs the remote collector

The chart renders `trica collector` as a Deployment of its own (`remoteCollector`), and can
install it without a server (`server.enabled: false`). One chart, not a second one: the release
packages one, and the collector and the server it speaks to then carry one version.

- **One replica, recreated.** The state directory holds one identity and one spool per target; two
  processes would share them. The claim is ReadWriteOnce, hence `Recreate`.
- **Its own ServiceAccount and labels**, so that the credentials of the equipment and the
  cluster-reading role belong to a pod that serves no request, and so that the server's Service
  and NetworkPolicy do not select it. The role is the same template as the in-server one.
- **Enrolment is unchanged**: one single-use token per target, as a file of a Secret.
- **`trica enrol ca`** prints the CA certificate, because the server image has no shell.

## Amendment (2026-12-23): a silent target is stale, wherever it runs

The server knew the interval of the targets of its own targets file only, so an instance reported
by a remote collector was never stale: a collector that stopped, or a link that was cut, left its
last "ok" on the board.

- **The collector declares, the server decides.** The health record carries two optional fields,
  `interval` and `timeout` (`sdk.Health`), which the runner sets on every record in both modes,
  and the engine keeps them in `source_health` (migration 00010). The targets file stays on the
  collector's host, and the protocol does not change: an older server ignores the fields, an older
  collector sends none.
- **Stale after three intervals plus a timeout**, the rule the server's own targets already had,
  with a **floor of 15 minutes** for what is declared over the transport: batches cross a network,
  wait in a spool while a link is down and are dated by another machine's clock. A target of the
  server's targets file keeps following the file, without the floor.
- **No declaration, no staleness.** The host agent and collectors built with the SDK that do not
  set the interval are unchanged: nothing says how often they should run.
- **Silence outranks the last result**, as before: a source that failed and then stopped
  reporting is `stale`.
- **The age is exposed by the server** (`trica_source_last_attempt_age_seconds` and
  `trica_source_stale_after_seconds`, by source), because the metrics of a collector behind a cut
  link are the ones that cannot be counted on. The alert rule belongs to whoever operates the
  monitoring.

Staleness is a statement about the collection, not about the objects: it changes no object, and
the absence sweep does not read it. The server never removes a health record by itself, since it
cannot tell a retired source from a cut link. An operator does, with `trica source retire`: the
command refuses a source heard within its threshold (a day for one that declares none) or still in
the server's targets file, removes the health record alone, never a claim or an object, and writes
one entry in the audit chain in the same transaction. There is no API route: like the other
administration commands it takes database access.
