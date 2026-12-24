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

The format of those files, the portal listener and the MCP endpoint are decided by their own
ADRs.

## Storage and activation

- **Ordinary tables, one migration per capability** (00011 for the core). The personal data is in
  columns commented `erasable`, all nullable, so that a ticket can be anonymised and keep its
  history. Actors (`user:<subject>`, `token:<id>`) are pseudonymous identifiers, as in the audit
  log, and stay. `desk_events` is append-only and takes identifiers, states, counts and sizes
  only: the store refuses a string with a space or an `@`.
- **Desk writes take turns.** Each holds the advisory lock 7426206 from its first statement to its
  commit, so that event identifiers grow in commit order and no two writers can deadlock. A
  help desk writes little enough for that. A ticket also carries a version, so that a writer who
  read an older state is told so (`stale-version`).
- **The definitions in force are in the database**, so that every replica serves the same ones and
  a ticket can keep the revision it was filed under. A server reads `desk.definitions_dir` when it
  starts, or when a person asks it to (the route comes later); it never reloads on a timer, so that
  who may approve changes at a moment somebody chose.
- **A revision only goes up.** A directory is activated when it passes the validator and its
  revision is strictly higher than the one in force, under the lock 7426207. The same content at
  the same revision changes nothing. A lower revision (a replica restarting on old files), another
  content at the same revision, and an invalid directory are refused: what is in force stays, the
  server keeps running, and `trica_desk_definitions_refused_total{reason}` counts it.
- **An activation is in the audit log**, with the revision, the fingerprint of the whole set and the
  names of the groups whose members changed, never their members. It is written before the
  activation commits: if it cannot be, nothing is activated.

## The engine: filing

- **Three fixed state machines** (ticket, approval line, task), the same for every type and
  pure: they list which moves exist, the engine says who makes them and when, and it makes no
  change of state they refuse. No move of an approval line is triggered by a delay.
- **Only a person files.** An API token never does. A token exchanged for a person files for
  that person only. The desk knows somebody by the verified e-mail of their token; without one,
  nothing is filed.
- **The requester is the beneficiary.** A filer of `filing.on_behalf` names them, either a
  colleague by address or a future colleague (name, arrival date, entity, no address), in which
  case the filer is who can be written to.
- **A form is filed once.** Answers are checked against the fields of the type and stored in
  one shape (trimmed texts, choices in the order the field declares them, nothing for no
  answer); their SHA-256, as JSON with sorted keys, is the fingerprint of the form. The
  database refuses to change what was filed (the form and its fingerprint, the type and
  revision, the amount, the beneficiary, the filer), except to blank it at anonymisation and to
  give an address to a beneficiary who had none.
- **The approval plan is drawn from the definitions in force**, read under the write lock, so
  that the lines and the revision a ticket keeps are those in force when it commits. Each line
  keeps its group, its fallbacks in order and its delay; the ticket keeps the revision and the
  fingerprint of its type.
- **Never opened for lack of a line.** A type that declares approvals and whose lines all leave
  a request out refuses it (`no-approval-route`), whatever the validator proved.
- **A preview** says what filing would do and refuses what filing would refuse; it writes
  nothing.
- **A line nobody may decide** stays requested, marked blocked, and is reported (an event, and
  a hook for the message to the administrators). The holder of a line is the first of its group
  and fallbacks that holds somebody who is neither the requester, the filer nor the decider of
  another line.

## The engine: decisions

- **A decision is the act of a signed-in person**: the principal is `Interactive` (ADR 0013),
  or the answer is `human-only`. An API token, a token exchanged for a person and another
  client are refused.
- **Eligibility is worked out when deciding**, from the verified address and the definitions in
  force: the person is in the group that holds the line now, which is its own group or the
  first fallback that holds somebody who may; they are neither the requester nor the filer and
  have decided no other line of the ticket, whether under the same address or the same account.
  Anything else is `not-eligible`.
- **Stages**: the lines of one stage are asked for together, the next stage when they are all
  approved. One rejection, which needs a reason, rejects the ticket and cancels the lines left.
  All approved opens it. Nothing is approved by a delay.
- **Each decision keeps the fingerprint of the form**, and is refused if the stored form no
  longer has it.
- **An activation reassesses** who holds every requested line, in its own transaction: a line
  may move to a fallback, become blocked, or be freed.
- **The reason** of a decision is text a person wrote: it is stored in an erasable column, and
  enters neither an event nor the audit log.

## The engine: tasks, transitions and visibility

- **Tasks are created when the ticket opens**, at filing for a type without approvals, else
  with the last approval, in the same transaction. They come from the type in the revision the
  ticket was filed under, and each `when` is read against the form as filed: what was approved
  is what is done, whatever is in force by then. All are open at once; their order is that of
  the type, and version 1 makes no task wait for another.
- **The ticket follows**: all lines approved, it opens; one rejected, it is rejected and the
  lines left are cancelled; its last task done, it is resolved; cancelled, its lines and its
  unfinished tasks are cancelled with it. A ticket without any task stays open until somebody
  resolves it.
- **A task is done by a person of its group**, as the definitions in force have it. A desk
  administrator who is not in the group does not do it.
- **A ticket is cancelled by its requester only**, or by its filer while the requester is a
  future colleague without an address.
- **One visibility rule, one SQL predicate**, used for a single ticket and for lists: the
  requester, the filer, who decided one of the lines, the group that holds a line being asked
  for, the group of one of the tasks, the group that handles the ticket, the groups that watch
  its type, and desk administrators. A member of a line's group loses sight of the ticket once
  a colleague has decided, unless another of these applies. People are known by their verified
  address; a program sees nothing.
- **Invisible is not found**: the answer for a ticket somebody may not see is the answer for a
  ticket that does not exist.
- **Watchers are those of the definitions in force**, copied to a table by each activation, as
  the groups are: taking a group off a type takes the tickets of the type from it, the old ones
  too.

## The engine: the hand-off to a provider

- **A port, and a person as the permanent adapter.** A provider is reached through an adapter
  (`internal/desk/provider`). With `manual`, or when the server has no adapter for a provider,
  a person pastes the text at the provider and says it is sent, with the reference or without it
  yet. An adapter that delivers by itself gets a row of the outbox, written with the click; a
  task done, cancelled or referenced by hand gives that delivery up.
- **A closed template, rendered by the server.** The text holds the ticket key, the type's
  label, the beneficiary's name and address (and, for a future colleague, the arrival date and
  entity), the answers of the fields marked `share_with_provider`, and the names of the files
  the person ticked (none until tickets hold files). Nothing else: no amount, no approver, no
  comment. Words are those of the revision the ticket was filed under, in English. A value
  that runs over several lines is indented, so that it cannot pass for another line of the
  template.
- **What was read is what is sent.** The click carries the digest of the text the person read
  and is refused (`handoff-changed`) if the text is no longer that one.
- **Only a signed-in person sends** (`human-only` otherwise), once. Nothing leaves at filing
  or at approval by itself.
- **`send` says whose click it is.** `on_click`: a member of the task's group, once the ticket
  is open. `on_filing` (types without approvals only): also the requester or the filer, who
  asked for it by filing and can send as soon as they have.
- **The task waits for the provider** (`waiting_external`) from the click, delivered or not.
  A reference holds no space and no `@`, and matches the provider's `ref_pattern`.

## The REST API

- **The API owns its types** (`api.Desk`, ADR 0025); `internal/deskapi` adapts the engine to them.
  The routes are in the table of the others, all under `/desk/`; all but `/desk/admin/` are served
  on the portal listener. Without a `desk` block they answer 404.
- **A token exchanged for a person is refused on these routes** (`human-only`): such a token has
  the person's rights on the desk's assistant endpoint only.
- **A decision is preceded by the visibility check**: whoever may not see a ticket is told it does
  not exist, and a program is refused before anything is read.
- **Every ticket answer says what the reader may do now** (`allowed`) and what they may not, with
  a reason code (`blocked`), worked out by the same rules as the act.
- **A duplicate is another ticket of the same type, for the same catalogue item (the field the
  amount is read from) and the same beneficiary**, neither rejected nor cancelled. It is told to
  who may approve and to desk administrators, and refuses nothing.
- **Internal notes, the text handed to a provider and its link are for who works the ticket**:
  never for its requester, whatever their groups, desk administrators apart.
- **The audit records of the desk hold identifiers, states and sizes**, never what was written.
- **Handling is POST and PUT, never PATCH**: each act has its own route and rule.
- **A resolved ticket is reopened within 7 days**, by its requester or who works it. Its tasks
  stay done, so it is resolved again by an explicit act, allowed only when no task is unfinished.
- **Reassigning a line decides nothing**: the line changes group, keeps its remaining fallbacks,
  and a member of the group decides it under the usual rules.

The address is bound to the first account that presents it ([ADR 0081](0081-desk-identity-binding.md)).

## Software agents

- **A token scope of its own, `desk`**: `desk.use` and nothing else, on the desk's MCP endpoint
  only. It expires, takes no other scope, and is bound to a source.
- **An agent is a member of a group through that source**, never of an approval or fallback
  group. Its visibility is that of its groups, on the types whose `agents.mode` allows agents.
- **The server holds the limits**, whatever a client offers: an agent never files, decides,
  sends to a provider, cancels or does a task, and a token exchanged for a person never decides,
  sends or cancels.

## Consequences

- A second domain in the product, with its own tables and its own rules; the inventory's rules
  (nothing deleted, one writer) do not apply to tickets.
- An identity provider with verified e-mail addresses that users cannot edit is a prerequisite.
- A deployment's policy file may already define a role named `requester` or `desk-admin`: it
  replaces the default one, as any role of the same name does.
