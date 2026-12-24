# ADR-0076: Request types are strict files, in a closed format

- **Status**: accepted (2026-12)
- **Concerns**: `internal/desk` (new), `docs/examples/desk`, [the format](../reference/desk-definitions.md).

## Context

The service desk (a module of trica, off unless configured) needs to know who its groups and
providers are, what its catalogs offer and which request types exist, with who approves what.
That is deployment data, changed by review, not by a form: who may approve a purchase must be
readable in a diff. The application catalog ([ADR 0071](0071-application-catalog.md)) already
works that way.

## Decision

1. **A directory of YAML files**, each starting with `format: trica-desk` and `version: 1`,
   holding any of `groups`, `providers`, `catalogs`, `types`. Exactly one file declares the
   integer `revision` of the whole set, which will order activations.
2. **Read strictly.** Unknown keys, anchors, aliases, several documents in a file, and a
   group, provider or catalog declared by two files are refused.
3. **Conditions are a closed language**, not expressions: `equals`, `in`, `not_in`,
   `has_tag`, `present`, `lt`, `lte`, `gt`, `gte`, and `all` / `any` over plain conditions
   (one level). Numbers compared are integers (cents for an amount), so that the server and
   the browser cannot disagree on a rounding.
4. **The whole grammar of version 1 is parsed from the start**, with a table saying which
   release serves each key and each value of a closed set. A key a build does not serve is
   refused with `not supported by this version`, never ignored: a definition that asks for a
   restriction, a retention or an agent's limits must not load without it. Anchors and aliases
   are refused because they would let a key reach a place the table does not look at.
5. **Parsing and validating are separate.** The parser answers "is this the format"; whether
   the definitions make sense is the validator's.
6. **The validator proves the approvals rather than trusting them.** It tries every answer
   that changes which lines apply and every pair of requester and filer, searching the
   orders in which people may decide: a filing with no line, an amount between two
   thresholds and a line with nobody left to decide it are refused before the definitions
   reach a server.
7. **Two evaluators, one set of vectors.** The browser previews the form with its own
   implementation of the conditions; `internal/desk/testdata/conditions.json` is run by the
   Go tests and by vitest, and a change to it runs both in CI.
8. **A lock beside the definitions.** `desk.lock` records the revision and a fingerprint of
   every group, provider, catalog and type, taken from the values as written: comments and
   the order of keys do not count, and a release that learns a new key does not change the
   fingerprint of definitions that do not use it. `trica desk lock --check`, run in the
   checks of the repository that holds them, fails when a content changes without the
   revision rising. It is checked where the change is reviewed because a server only ever
   sees one version.

## Consequences

- A release that starts serving a key changes the table; the format version stays 1.
- A definition that is valid today can be refused after a change of groups alone: the proofs
  read the members.
- A bundle using a later feature fails in the deployment's checks before it reaches a server.
- Adding a key that is not in the grammar is a change of the code, the table and this format.
- The releases in the table are the planned ones; a feature that moves changes the table.

## Alternatives

- **A form builder in the console**: who approves would live in the database, unreviewed.
- **An expression language** for conditions: two evaluators to keep identical, and rules
  that a reviewer cannot read at a glance.
- **Accept and ignore later keys**: silently weaker definitions.
