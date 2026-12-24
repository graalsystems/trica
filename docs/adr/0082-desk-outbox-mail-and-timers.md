# ADR-0082: the desk tells and waits through one outbox and one worker

- **Status**: accepted (2026-12)
- **Concerns**: `internal/desk`, `internal/desk/notify`, the `desk` configuration block, [ADR 0074](0074-service-desk-module.md)

## Context

A service desk has to tell people that something awaits them, and to act when nobody does
anything. Neither may lose a message when a server stops, send it twice because there are
several replicas, or copy what people wrote into a mail box.

## Decision

- **The outbox is written with the event.** Appending an event that somebody is to be told of
  adds, in the same transaction, a row to `desk_outbox` and a `NOTIFY trica_desk`. The row says
  what happened, not to whom. Whatever replica or role made the change, it is told.
- **One worker.** Every full server has one, and only the one holding the advisory lock
  7426205 acts in a pass. It is woken by the notification and at least every 30 seconds. A
  failed pass is counted and tried again; it never stops the server.
- **Recipients are worked out at delivery**, as things stand then: who holds a line now, who is
  in a task's group. A line decided in the meantime tells nobody. Each recipient gets a row of
  their own; its address is erased once the message is delivered or given up.
- **Retries**: after 1 minute, then four times longer each time, 6 hours at most; given up after
  8 attempts. Delivery is at least once.
- **A mail carries a link and no text of a ticket**: its key, the label of its type from the
  definitions, what is awaited, and the address in the portal. The templates have no field for
  anything else. What a mail server answers is not kept: only the step and the SMTP code.
- **STARTTLS is required** unless the configuration says otherwise.
- **Time never approves.** An approver is reminded at half the delay of a line and at its due
  date. Then, as the type says: `wait` (the default) leaves it; `reject` rejects the ticket, by
  `system:desk`; `escalate` hands the line to the next fallback that holds somebody eligible,
  with a new delay, and waits when there is none. An escalation is remembered by its event.
- **A task open for `remind_after_days`** reminds its group once. **A resolved ticket closes**
  after 7 days.
- **An activation that changes who approves is told** to who was and who is in the approval and
  fallback groups that changed, and to the administrators.

## Webhooks

- **Identifiers only.** A receiver is told the key, type, kind, state and version of a ticket and
  the phase it reached, and reads the rest under its own rights. `run_key` is `<key>:<phase>`.
- **The ticket as the event left it** is kept in the outbox row, so that every attempt sends the
  same bytes under the same `Idempotency-Key`, the row's identifier.
- **https only, no redirect**: the proof goes nowhere else.
- A receiver that answers 401, 404, 409 or 422 will not change its mind by itself: the desk
  administrators are mailed, once a day for each destination, and the retries go on.

## Consequences

- Without a mail server the desk works and tells nobody; one warning says so at start.
- The administrators of the desk are a list of addresses in the configuration: the server
  knows the people of a role only when they sign in.
