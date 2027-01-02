# Desk definitions

> Format `trica-desk`, version 1 ([ADR 0076](../adr/0076-desk-definitions-are-strict-files.md)). A
> server with a `desk` block reads them when it starts and activates a higher revision ([ADR
> 0074](../adr/0074-service-desk-module.md)). [`trica desk`](desk-cli.md) checks them, previews
> who would approve a request and locks their revision (see [What is refused](#what-is-refused)).
> [`trica glpi-mock`](glpi-mock.md) stands in for a provider of adapter `glpi` in a try.

A definitions directory holds `*.yaml` / `*.yml` files (hidden files are ignored), at most
4 MiB together. Each file starts with `format: trica-desk` and `version: 1`. Exactly one
declares `revision`, a positive integer for the whole set. Unknown keys, anchors, aliases,
several documents in one file and a name declared by two files are refused. Generic examples:
[`docs/examples/desk/`](../examples/desk/), with their `desk.lock`.

Labels (`label`, `title`, `description`, `help`) map a language code to a text.
`everyone` is a reserved group meaning any caller of the desk.

## Sections

| Section | Content |
|---|---|
| `groups.<name>` | `label`, `members` (e-mails), `sources` |
| `providers.<name>` | `label`, `adapter` (`manual`, `glpi`), `url`, `new_ticket_url`, `link_template`, `ref_pattern` |
| `catalogs.<name>[]` | `key`, `label`, `price_cents` (without tax), `currency`, `tags` |
| `categories[]` | `key`, `title`, `description`, `icon` (one of `laptop`, `key`, `shield`, `users`, `building`, `wallet`, `cart`, `wrench`, `alert`, `cloud`, `document`, `briefcase`, `mail`, `phone`, `question`, `star`), in display order |
| `types[]` | `key`, `kind` (`request`, `incident`), `title`, `description`, `filing`, `fields`, `amount_from`, `approvals`, `tasks`, `watchers`, `routing`, `restricted`, `restricted_to`, `sla`, `agents`, `retention`, and, for the home of the portal, `category` (a key of `categories`), `keywords` (words by language) and `general` |

| Inside a type | Keys |
|---|---|
| `filing` | `by`, `on_behalf` (groups) |
| `fields[]` | `key`, `kind` (`text`, `long_text`, `choice`, `multi_choice`, `number`, `amount`, `date`, `boolean`, `file`, `object`), `label`, `help`, `required`, `catalog`, `options`, `share_with_provider`, `max_length`, `currency`, `min_files`, `max_files`, `min_files_if` (`when`, `min`), `source`, `filter` (`hosting`) |
| `fields[].options[]` | a key alone, or `key`, `label`, `tags`, `days` |
| `approvals[]` | `stage`, `group`, `when`, `fallback` (groups, in order), `due_days`, `on_timeout` (`escalate`, `reject`, `wait`) |
| `tasks[]` | `key`, `kind` (`internal`, `external`), `label`, `group`, `provider`, `send` (`on_click`, `on_filing`, `after_approval`), `when`, `remind_after_days`, `after_days_of` |
| `routing` | `group`, `from_object_owner` |
| `sla` | `respond_hours`, `resolve_days` |
| `agents` | `mode` (`none`, `analysis`, `act`), `groups`, `may_resolve` |
| `retention` | `keep_days` |

## Tasks and watchers

The tasks of a type are created when a ticket opens, in the order written, those whose `when`
holds on the answers as filed. A ticket keeps the revision it was filed under: changing the
tasks of a type does not change the tickets already filed. A group named by `watchers` sees
every ticket of the type, and stops seeing them when it is taken off.

## Hand-off to a provider

The text handed to a provider holds the ticket key, the type's `title`, the beneficiary, and
the answers of the fields marked `share_with_provider`, under their `label` (English). A
`send: on_click` task is sent by its group; a `send: on_filing` task also by the requester or
the filer. A provider's `ref_pattern` is matched against a whole reference, and
`link_template` takes it, URL-encoded, at `{ref}`.

## Answers

A `text` answer holds at most `max_length` characters, 500 when the field sets none; a
`long_text` one 4000. Texts are trimmed, and only `long_text` takes line breaks. A
`multi_choice` answer is stored in the order the field declares its choices.

A `file` answer is a list of identifiers of uploads the filer made first (`POST
/api/v1/desk/attachments`), and holds at most `max_files` of them: 1 when the field says none or 0, at
most 20. It needs at least `min_files`, and at least 1 when the field is `required`. `min_files_if` is a
list of `{when, min}`: the minimum is the largest of `min_files` and the `min` of each entry whose
condition (the closed conditions of the next section, read on the other answers) holds. Only PDF, PNG,
JPEG and plain text are accepted, at most 10 MiB each and 25 MiB per ticket. The files are not part of the form
digest; the SHA-256 of each enters the digest a decision keeps ([ADR 0088](../adr/0088-desk-attachments.md)).

## Conditions

A condition is a mapping with exactly one operator. A value is a string, a boolean or an
integer.

| Form | Operators |
|---|---|
| `{equals: {field: value}}` | `equals` |
| `{in: {field: [a, b]}}` | `in`, `not_in` |
| `{has_tag: {field: tag}}` | `has_tag` |
| `{present: field}` | `present` |
| `{lt: {amount: 50000}}` | `lt`, `lte`, `gt`, `gte` (integers; cents for an amount) |
| `{all: [condition, ...]}` | `all`, `any`, over plain conditions only |

### Evaluation

The server and the browser evaluate a condition identically
([shared vectors](../../internal/desk/testdata/conditions.json)):

- A missing answer makes a test false; `not_in` is the negation of `in`, so it is true then.
- No conversion: the text `"3"` is not the integer `3`. `lt` to `gte` are false on anything
  but a whole number no larger than 2^53 - 1.
- On a multiple choice, `equals` and `in` hold when one of the chosen values does.
- `present` is false for no answer, an empty text and an empty list; `false` and `0` are answers.
- `has_tag` reads the tags of the chosen items or options.
- `amount` is the amount of the request, read from the field named by `amount_from`.

## Software agents

A group lists the sources of the agents it holds in `sources` (`kind:name`, the source an
[agent token](security.md#agents-of-the-service-desk) is bound to). An approval or fallback
group takes none, and a source does not count as one of the people a group needs.

`types[].agents` says what agents may do on a type: `mode: none` (the default, and the only one
of a restricted type) keeps its tickets from them; `analysis` lets them read those their groups
reach and write internal notes; `act` also lets them act, in releases that serve it. `groups`
(where an agent may route a ticket) and `may_resolve` go with `act`.

## Categories, keywords and the general type

All optional: a file without them loads as before and the portal shows its types in one group.
`categories` is a list, and its order is the display order (across files, in file-name order).
A category has a `key`, an English `title`, and optionally a `description` and an `icon` from the
closed list above, which the UI draws itself (nothing is fetched). A type names its category by
`key`, adds `keywords` by language (`{en: [laptop, pc], fr: [ordinateur]}`), which the search
reads in every language whichever the page is in, and at most one type may say `general: true`:
the portal proposes it when a search finds nothing. A type with no category goes to a last
group, "Other", shown only when there are categories. `trica desk check` refuses an unknown
`types[].category` or `categories[].icon` (naming the value and the closed list), an empty or
duplicate category key, a `general` that is not a boolean and a second `general: true`. The lock
digests `categories` as one ordered list: a reorder changes it.

## Since which release

A key or value of a later release is refused with `not supported by this version`, even when
empty. Releases are the planned ones. This build serves 0.2.0, 0.2.3 and 0.3.0; `retention` is planned
for 0.3.0 but stays refused until its own story.

| Since | Keys and values |
|---|---|
| 0.2.0 | everything not listed below |
| 0.2.3 | `categories`, `categories[].key`, `categories[].title`, `categories[].description`, `categories[].icon`, `types[].category`, `types[].keywords`, `types[].general` |
| 0.3.0 | `types[].fields[].min_files`, `types[].fields[].max_files`, `types[].fields[].min_files_if`, `types[].fields[].min_files_if[].when`, `types[].fields[].min_files_if[].min`, `types[].fields[].kind: file` |
| 0.4.0 | `types[].restricted`, `types[].restricted_to`, `types[].sla`, `types[].fields[].source`, `types[].fields[].filter`, `types[].fields[].options[].days`, `types[].fields[].filter.hosting`, `types[].tasks[].after_days_of`, `types[].routing.from_object_owner`, `types[].sla.respond_hours`, `types[].sla.resolve_days`, `types[].fields[].kind: object` |
| later | `types[].tasks[].send: after_approval`, `types[].retention`, `types[].retention.keep_days` |

## What is refused

All problems are reported together.

| Where | Refused |
|---|---|
| everywhere | a name of a group, provider, catalog, item, type, field, option, tag or task that is not lower case letters, digits, `-` and `_` (at most 64), or is declared twice; a label without `en` |
| groups | declaring `everyone`; no member; a member that is not an e-mail or is listed twice |
| providers | no `adapter`; `glpi` without `url`; a URL that is not http(s); a `link_template` without `{ref}`; a `ref_pattern` that does not compile |
| catalogs | an empty catalog; a price out of range or without a three-letter `currency`; a currency without a price |
| types | no type at all; no `kind`, `title` or `filing.by`; an unknown group (`everyone` is allowed in `filing` only); an incident without `routing.group`, or whose group holds fewer than two people |
| fields | `min_files`, `max_files` or `min_files_if` on a field that is not a file; a negative count; `min_files` above `max_files`; a `min_files_if` without `when` or with a `min` above `max_files`; no `kind`; a choice without exactly one of `catalog` and `options`; `max_length` outside text fields; an amount field without `currency`; a field named `amount` that `amount_from` does not read |
| `amount_from` | an unknown or optional field; a field that is neither an amount nor a choice in a catalog; an item without a price; prices in several currencies |
| approvals | no `stage` (from 1) or `group`; a group named twice; a group and its fallbacks holding fewer than two people; a group with machine sources; `on_timeout` without `due_days` |
| tasks | no `kind` or `group`; a provider or `send` on an internal task; an unknown provider or no `send` on an external one; `send: on_filing` on a type with approvals |
| conditions | an unknown field; a value the field can never have; a tag no choice carries; `has_tag` on a field that is not a choice; `lt` to `gte` on an optional field or one that is not a number or an amount |

### Proofs on the approval lines

For every type with approvals, every answer that changes which lines apply is tried (at
most 4096 combinations):

- every request finds at least one line;
- no amount is left out: once the lines that read `amount` cover an amount, they cover every
  higher one, whatever other line always applies;
- every line applies to something;
- every line finds a decider, for every pair of requester and filer the type accepts. The
  requester and the filer never decide, a person decides one line of a ticket at most,
  stages run in order, and the `fallback` groups serve in order, only when nobody before
  them may decide. Somebody in no group (a future colleague) is one of the requesters.
