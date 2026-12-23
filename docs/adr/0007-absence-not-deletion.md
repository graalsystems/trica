# ADR-0007: Absence, never deletion

- **Status**: accepted (2026-10)
- **Concerns**: `internal/reconcile`, `internal/store`

## Context

The specification: an object not observed for a configurable duration becomes absent, and is
never removed without a trace.

## Decision

- `SweepAbsent` marks `absent` every observed object whose last observation is older than the
  policy's `AbsentAfter` (30 minutes by default). Objects only ever declared never go absent.
- An absent object that is seen again becomes active again, with the same id and history.
- The inventory tables have no DELETE path; the only removal is a database restore.

## Consequences

- Inventories grow; the absent objects are filtered out of default views and searches, and kept
  for history.

## Amendment (2026-11-25): declared objects a document of record no longer names

A declared object is never swept: nothing is expected to see it. A full-scope declared batch that
sets `withdraw_omitted` (the application catalog, `trica import --scope full`;
[ADR 0071](0071-application-catalog.md)) is the whole of what its source declares: the claims it
held on the objects it no longer names are withdrawn, identifiers excepted, and an object no
collector ever observed and nothing else claims becomes absent at once, still named. Nothing is
deleted; declared again, it is active again.

## Amendment (2026-12-23): a collection that stopped is not an absence

The sweep looked at `last_seen` alone, so anything that stopped the collectors (a cut link, a
stopped process, expired credentials) marked everything they watch absent after `AbsentAfter`,
and a target whose interval is longer than `AbsentAfter` flapped between its runs.

- An object is swept only when its sources have **looked again and missed it**. A source holds an
  object it claims while its health record (`source_health`) has no success later than
  `last_seen + confirm_every`. A pass that sees the object leaves `last_seen` within that distance
  of its success (the heartbeat), so only a later, successful pass that did not see it releases it.
  A failed pass does not count.
- **All** claiming sources must release the object, not one of them: a source that still works
  says nothing about what another one, currently cut off, would see.
- A declared claim holds nothing: declaring is not seeing. A source without a health record holds
  nothing either, so its objects follow `AbsentAfter` alone, as before.
- `policy.source_silent_after` (7 days) bounds the wait: a source whose last success (or, if it
  never succeeded, the object's `last_seen`) is older than that holds nothing.

The cost: an object that disappears together with its only source (a host running the agent that
is switched off, a target removed from the targets file) goes absent after 7 days, not 30 minutes;
so does an object that one source misses while another claiming source is silent. The heartbeat
also adds up to `confirm_every` before a miss is counted. Lower `source_silent_after` to trade
that delay against tolerance of outages. Nothing says yet that a source is silent; that is a
separate change.
