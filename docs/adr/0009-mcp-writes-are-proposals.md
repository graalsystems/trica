# ADR-0009: MCP is read-only by default; writes are proposals

- **Status**: accepted (2026-10), amended (2026-12: decisions can be reserved to people)
- **Concerns**: `internal/mcp`

## Context

The specification: read by default; writing only through dedicated tools that create a change
proposal. An LLM client may follow injected instructions.

## Decision

- Every MCP read tool answers in one call where possible, paginated, with a counted summary
  first.
- Write tools build an `sdk.Batch` from source `mcp:<client>` and submit it. The default policy
  lists `mcp:*` under `Propose`, so the batch becomes a proposal with its preview; a human
  approves it in the UI.
- The MCP server authenticates with scoped tokens; a token without the write scope does not
  see the write tools at all.

## Consequences

- An injected instruction can at most create a proposal, which is visible and reviewable.

## Amendment (2026-12): decisions can be reserved to people

"A human approves it in the UI" was a practice, not a rule: any credential with the `approve`
action could decide a proposal, an API token with the `admin` scope included.

`auth.human_only_decisions` makes it a rule. With it, `POST /proposals/{id}/approve` and
`/reject` need an interactive principal (ADR 0013: a person signed in to one of
`auth.oidc.interactive_clients`); anything else gets a 403 `human-only`, recorded as a denied
decision. It is **off by default**: automations that decide proposals today keep working, and an
operator who wants the guarantee turns it on. The server refuses to start with it and no
interactive client, since nobody could then decide. MCP has no decision tool, with or without it.

## Amendment (2026-12)

The service desk's endpoint, `/mcp/desk` (ADR 0083), has two tools that write directly, with
no proposal: a person files a ticket, which its approvals then govern, and a person or a
software agent writes an internal note. Neither touches the inventory, and both are
idempotent on a key the caller gives.
