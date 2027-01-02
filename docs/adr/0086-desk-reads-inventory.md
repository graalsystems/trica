# ADR-0086: The service desk reads the inventory to offer the devices of a person

- **Status**: accepted (2027-01)
- **Concerns**: `internal/desk`, `internal/deskapi`, `internal/api`, `internal/mcp`, `web/src/desk`
- **Amends**: ADR 0079 (portal listener), ADR 0080 (portal role)

## Context

Forms ask which computer a request is about and the person types it. The inventory knows it:
a `device` carries a current `used_by` relation to a `person`, who has an e-mail address. The
desk has read nothing of the inventory so far, and the portal listener serves nothing of it
(ADR 0079).

## Decision

- **A field kind, `object`**, with `source: requester_devices`, the only source of this
  release (served from 0.2.3). `filter` stays unserved. The field refuses `catalog`,
  `options`, `max_length`, `currency` and `amount_from`; no condition may read it.
- **Answer shape.** `{"id": "<uuid>"}` to choose a device, or `{"text": "<words>"}` to say
  which one in words; exactly one. `text` is always accepted, so that somebody whose device is
  not listed can still file. The ticket keeps a copy made at filing, `{id, name, model, os,
  serial}` or `{text}`, in `desk_tickets.form` (JSON: no migration). Nothing is looked up
  again when a ticket is read, so a device that became absent still reads well.
- **Reading is SELECT-only and in one file**, `internal/desk/inventory.go`. No other desk file
  mentions `objects` or `relations`, and a test reads every file to hold that. `internal/reconcile`
  stays the only writer of the inventory; filing, previewing and looking up change no row of it.
- **Who the person is.** The verified e-mail of the session, lower-cased, equal to the
  lower-cased `attrs.email` of an active `person` object. It is never a parameter: a `for` that
  carries the caller's own address in any case means "myself". Several persons with one address:
  their devices are unioned. A device is offered when it is an active `device` with a current
  (`upper_inf(valid)`) `used_by` relation to such a person.
- **Somebody else.** `GET /api/v1/desk/types/{type}/fields/{field}/options?for=` with another
  address, and `GET /api/v1/desk/people?type=&q=`, need the right to file that type on behalf
  (`filing.on_behalf`, the check `mayFile` makes). `q` has at least 3 characters and at most 10
  people come back, with their name and address only. Enumeration is thereby bounded and
  *accepted*: an entitled filer can still browse people by name.
- **Uniform refusal.** The refusal is a 403 `not-allowed` whose body does not depend on whether
  the person, the type's field or a device exists. An unknown person gives an empty list,
  identical to a person without device.
- **Re-resolution at filing.** `Engine.prepare`, so `File`, `Preview` and the MCP filing tool,
  resolves each `id` by the same query as the options, for the requester of that submission
  (the beneficiary when `for` carries an address). A forged, malformed, unknown, absent,
  somebody else's or no longer related device is refused with one message on the field. A future
  colleague has no person in the inventory: an `id` is refused, a `text` accepted. The
  inventory is read only when the form holds an object answer: plain forms never depend on it.
- **Tokens.** A software agent, an API token or a token exchanged for a person is refused as for
  filing; a delegated token may ask for its own devices only.
- **Sharing with a provider.** `share_with_provider: true` is allowed on an object field (false
  by default). The hand-off then carries name, model, os and serial, or the text, and never the
  inventory identifier nor a link.
- **On the ticket.** The answer is shown to everyone who reads the ticket, with `openable`
  true only for a reader holding the inventory read right on devices; only then does the
  console link the object. The portal never links.
- **MCP.** `desk_describe_request_type` lists the field with its source and `desk_lookup_options`
  answers for it, by the same function as REST. There is no people-search tool: `for` takes an
  address.

## Consequences

- The portal role (ADR 0080) shares the database and now reads `objects` and `relations`. This
  is *accepted*: it holds no collector secret, and what it serves of them is the fields above.
- A definitions file using `kind: object` is refused by an older build at reload; the old
  revision stays in force. Reverting the change needs no migration.
