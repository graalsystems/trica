# ADR-0083: The service desk has its own MCP endpoint

- **Status**: accepted (2026-12)
- **Concerns**: `internal/mcp`, `internal/desk`, `internal/auth`, `internal/wiring`

## Context

Assistants file requests and follow them for people, and software agents prepare the work of
the desk's groups. They reach the desk over MCP (ADR 0017). The inventory's endpoint offers
tools whose audit record keeps the arguments, and a client approves each tool definition: the
desk's tools carry what people wrote about people, and must be approved, granted and reviewed
apart.

## Decision

- **A second mount, `/mcp/desk`**, with its own server, instructions and tool list. Without a
  `desk` block it answers 404. The inventory's tools are not offered there and the desk's are
  not offered on `/mcp`.
- **No tool decides, sends to a provider, cancels, closes, reopens, erases or administers.**
  The interface the MCP package takes from the desk has no such method. Those stay a
  signed-in person's, in the console.
- **Who calls.** A person, with a token the REST API would accept or one of `mcp.audiences`;
  or a software agent, with an API token of the `desk` scope (ADR 0074), which works on this
  endpoint and nowhere else. `mcp.audiences` is accepted on the MCP paths only: a token
  exchanged for an assistant is not a REST credential, and is never a person at a keyboard.
- **Definitions are a contract.** `trica mcp tools --json` prints them,
  `internal/mcp/testdata/desk_tools.golden.json` pins them and a test fails when they change.
  A change is named in the release notes: clients close a tool whose definition changed until
  it is approved again. Read tools say `readOnlyHint: true`. Every tool has an output schema.
- **Two writes** (amending ADR 0009). `desk_open_ticket` files as the person who calls, after
  a preview that says who will approve; `desk_add_comment` writes an internal note, never a
  public one. Both take an `action_key`, and the note the `expected_version` of the ticket.
- **What the caller may do is data.** Every ticket answer lists `allowed` and `blocked`, the
  latter with a reason code (`human-only`, `not-eligible`, `not-in-group`, `not-allowed`,
  `invalid-transition`), so that an assistant sends the person to the console instead of
  trying.
- **Every free text is marked**: `{untrusted: true, text, author_kind, truncated}`. An answer
  holds at most 48 KiB of structured content; older comments are left out first and counted.
- **The audit record is closed by default.** Of a call to a desk tool it keeps the tool, the
  outcome, the ticket or type named and the identifiers and counts of the arguments. Every
  other argument, a new one included, is kept as its length (unlike ADR 0017, which keeps the
  inventory's arguments).

## Consequences

- An agent sees the tickets of the types whose `agents.mode` is `analysis` or `act`, through
  the groups that list its source; it is offered those types and may file none.
- The protocol library repeats the structured content as text for older clients: an answer on
  the wire is about twice the bound.
- A new desk tool is a method of the narrow interface, an entry of the golden file and a
  release note.
