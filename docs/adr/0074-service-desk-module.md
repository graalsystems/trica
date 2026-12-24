# ADR-0074: a light service desk, as an optional module beside the inventory

- **Status**: accepted (2026-12)
- **Concerns**: `internal/desk`, `internal/auth`, the `desk` configuration block, [ADR 0013](0013-authentication-and-audit.md), [ADR 0005](0005-single-writer.md)

## Context

The people who depend on an inventory also ask for things and report that things are broken: a
new laptop, a licence, an incident on an application. The inventory already knows the people,
the devices and the applications those tickets are about. Until now trica only mirrored tickets
of an external tracker (the `ticket` object type).

## Decision

- **A module, off by default.** The desk exists when the configuration has a `desk` block;
  without it nothing is served (desk paths answer 404) and nothing changes for an inventory.
- **trica owns the ticket**: its type, its state machine, its approvals, the portal and the
  hand-over to a provider. Automation and assistants are actors on a ticket, never its engine,
  and the desk works with none.
- **Tickets are not claims.** They live in tables of their own beside the inventory (as themes
  do, ADR 0054): their text must be erasable, so it enters neither the bitemporal store, nor the
  audit chain, nor a message, nor an event. Anything the desk ever writes to the inventory goes
  through the reconciliation engine as an `sdk.Batch` (ADR 0005), as a source of kind `desk`,
  which no token may be bound to.
- **An approval is the act of a signed-in person, and the server enforces it** with the
  `Interactive` flag of ADR 0013. A server with a desk and no `auth.oidc.interactive_clients`
  does not start. No MCP tool decides.
- **Two actions, two roles**, apart from the inventory's: `desk.use` (role `requester`) and
  `desk.admin` (role `desk-admin`, which also has `desk.use`). `viewer`, `operator` and `admin`
  do not include them, no token scope grants them, and a role holding one takes no type or site
  restriction. Who may file for someone else, approve or work a ticket is not a role: the desk
  derives it from the groups of its definitions, by verified e-mail.
- **Request types are files**, validated as a whole, like the application catalogue: adding a
  type needs no release.

The format of those files, the storage, the portal listener and the MCP endpoint are decided by
their own ADRs.

## Consequences

- A second domain in the product, with its own tables and its own rules; the inventory's rules
  (nothing deleted, one writer) do not apply to tickets.
- An identity provider with verified e-mail addresses that users cannot edit is a prerequisite.
- A deployment's policy file may already define a role named `requester` or `desk-admin`: it
  replaces the default one, as any role of the same name does.
