# ADR-0081: An address belongs to the first account that presents it to the desk

- **Status**: accepted (2026-12)
- **Concerns**: `internal/desk`, `internal/deskapi`, migration 00015, ADR 0074

## Context

The service desk knows people by the verified e-mail address of their token (ADR 0074): groups
name addresses, and tickets and decisions keep them. An identity provider can give an address
again, to a homonym or a successor. The newcomer would then inherit the approval groups of the
former holder, and their tickets.

## Decision

- **The desk binds `(sub, e-mail)` on first use**, in `desk_identities`. The first subject to
  present an address holds it.
- **Another subject presenting it has none of the rights the address gives**: it files, decides,
  comments and handles nothing (403 `identity-conflict`), and is in no group. It reads the
  tickets filed under its own subject. `GET /me` says so (`desk.identity_conflict`).
- **A desk administrator confirms it** (`POST /desk/admin/identities/confirm`), as a signed-in
  person and for somebody else than themself. The subject that held the address loses it.
- **A subject keeps a row for each address it presented.** A person whose address changes keeps
  the former one: it does not pass to whoever signs in with it next.
- **The migration binds who already filed or decided**, the earliest first.

## Consequences

- A person given a new account (a new subject) waits for an administrator before they can act.
- Every use of the desk by a person reads their binding.
- Nothing tells the administrators of a conflict yet: they see it in
  `GET /desk/admin/identities`, or the person tells them.
- A line whose only eligible member is in conflict is not reported as blocked.
- Anonymisation blanks the name; erasing a subject also deletes its rows.
