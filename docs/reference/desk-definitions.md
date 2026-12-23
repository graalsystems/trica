# Desk definitions

> Format `trica-desk`, version 1 ([ADR 0074](../adr/0074-desk-definitions-are-strict-files.md)).
> So far the format is **parsed only**: no command and no server reads these files yet, and
> nothing checks that they make sense (see [Not checked yet](#not-checked-yet)).

A definitions directory holds `*.yaml` / `*.yml` files (hidden files are ignored), at most
4 MiB together. Each file starts with `format: trica-desk` and `version: 1`. Exactly one
declares `revision`, a positive integer for the whole set. Unknown keys, anchors, aliases,
several documents in one file and a name declared by two files are refused. Generic examples:
[`docs/examples/desk/`](../examples/desk/).

Labels (`label`, `title`, `description`, `help`) map a language code to a text.
`everyone` is a reserved group meaning any caller of the desk.

## Sections

| Section | Content |
|---|---|
| `groups.<name>` | `label`, `members` (e-mails), `sources` |
| `providers.<name>` | `label`, `adapter` (`manual`, `glpi`), `url`, `new_ticket_url`, `link_template`, `ref_pattern` |
| `catalogs.<name>[]` | `key`, `label`, `price_cents` (without tax), `currency`, `tags` |
| `types[]` | `key`, `kind` (`request`, `incident`), `title`, `description`, `filing`, `fields`, `amount_from`, `approvals`, `tasks`, `watchers`, `routing`, `restricted`, `restricted_to`, `sla`, `agents`, `retention` |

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

## Since which release

A key or value of a later release is refused with `not supported by this version`, even when
empty. Releases are the planned ones.

| Since | Keys and values |
|---|---|
| 0.2.0 | everything not listed below |
| 0.3.0 | `groups.*.sources`, `types[].agents`, `types[].retention`, `types[].fields[].min_files`, `types[].fields[].max_files`, `types[].fields[].min_files_if`, `types[].fields[].min_files_if[].when`, `types[].fields[].min_files_if[].min`, `types[].agents.mode`, `types[].agents.groups`, `types[].agents.may_resolve`, `types[].retention.keep_days`, `types[].fields[].kind: file` |
| 0.4.0 | `types[].restricted`, `types[].restricted_to`, `types[].sla`, `types[].fields[].source`, `types[].fields[].filter`, `types[].fields[].options[].days`, `types[].fields[].filter.hosting`, `types[].tasks[].after_days_of`, `types[].routing.from_object_owner`, `types[].sla.respond_hours`, `types[].sla.resolve_days`, `types[].fields[].kind: object` |
| later | `types[].tasks[].send: after_approval` |

## Not checked yet

The parser accepts definitions that make no sense: a group or catalog that does not exist, a
duplicate type or field key, a missing required key, a condition on an unknown field, an
approval nobody can give. These are the validator's rules, not written yet.
