# REST API

`internal/api` serves the inventory over HTTP under `/api/v1`. The OpenAPI 3.1 document is **not
written by hand**: `GET /api/v1/openapi.json` generates it, at each request, from the route table
and the schema registry, so a custom type or attribute is in the document (and in `/schema`) as
soon as it is in the registry, with no restart. A test compares the document with the routes the
server actually serves, and validates real traffic (requests and responses) against the document.

`trica server` mounts it at `/api/v1/` (`internal/wiring`, [ADR 0025](../adr/0025-server-wiring.md)):
the `Authorizer` is `internal/auth` (API tokens and OIDC JWTs, RBAC policy), the `Auditor` is the
hash-chained audit log, and a rate limit applies. `api.New(Config)` returns a `*Server`;
`Handler()` serves paths under `api.Prefix`. A token speaks as the source it is bound to
(`trica token create --source arista:sw-a1`), or as `api:token-<id>` when it has none
([ADR 0028](../adr/0028-token-bound-source.md)). People and unbound tokens are strict callers: a
value the schema refuses rejects the whole batch with 422; a bound token is treated as the
collector it stands for, and gets a warning instead ([ADR 0005](../adr/0005-single-writer.md)).

## Endpoints

| Method and path | Action | What it does |
|---|---|---|
| `GET /healthz`, `GET /readyz` | none | Liveness; readiness (the database answers). No credential needed |
| `GET /openapi.json` | read | The generated OpenAPI document |
| `GET /me` | any | Who the caller is and which actions it holds globally (`actions`, possibly empty). Any authenticated caller is answered, one without any role included. The web UI uses it to decide which controls to offer; a grant limited to some types or sites can still be refused on one object, and every call is checked again |
| `GET /health/collection` | read | Last run of every source; `module` is the kind of the collector module the source belongs to (its prefix), when this build has one. `interval_seconds` is what the source declared, `stale_after_seconds` the silence after which it is stale and `stale: true` when it is past it (each absent otherwise; see [collectors](collectors.md)) |
| `GET /collectors` | read | The collector modules of this build (ADR 0055): `{modules: [{kind, title, vendors, protocol, summary: {en, fr}, deployment, collects, read_only, address, credentials: {username, secret: {use, meaning}}, options: [{name, type, default, values, description}], tested, evidence, docs, docs_url, counts: {instances, ok, failing, pending, stale}}], unregistered: [<health row>]}`; `unregistered` are the sources no module claims (a collector built with the SDK) |
| `GET /collectors/{kind}` | read | One module (404 when this build has none of that kind) |
| `GET /collectors/{kind}/instances` | read | Its instances, failing first then stale, pending and ok; `status` filters (400 on another value). Each is `{source, kind, name, origin: server\|reported, status, config, health}`: `config` is the target of the targets file (`address`, `interval_seconds`, `timeout_seconds`, `domain`, `tls`, `options`, and `credentials: {username, secret_ref}` for an `admin` caller, `credentials_hidden: true` for the others), absent for a reported instance; `health` is the row of the health board, absent while pending |
| `GET /collectors/{kind}/instances/{name}` | read | One instance (404) |
| `GET /schema`, `GET /schema/types/{type}` | read | Types, attributes, relation types (built-in and overlay) |
| `GET /objects` | read | List, with `q` (TQL), `type`, `sort`, and `mounted` (`true` keeps the objects mounted in a rack now, `false` those mounted in none: the same as `rel.mounted_in:*` and `-rel.mounted_in:*`, ANDed with `q`; another value is 400; ADR 0052). Pages. Each item carries `parent: {id, type, display}` when it has a parent the caller may read, and `device` (same shape) when that parent is not a device: the nearest device above it that the caller may read, e.g. the server of a disk that sits in a controller (additive; ADR 0065). `display` of a cpu, memory module, disk, power supply, module or application is built from the type's display template, not the bare `name` attribute |
| `GET /relations` | read | The current relations of some types across the inventory, both ends named (`from`, `to`: id, type, display, parent, site). `type` is required: a comma list of at most 8 registered relation types. Listed only if the caller may read both ends. Pages, ordered by id; scans at most 5,000 candidates. Built for views that need the links in bulk (the topology page) |
| `GET /topology/map` | read | One level of the topology map (ADR 0051). Query: `level` (`global`, `site`, `room`, `rack`, `unplaced`), `id` (the site, room or rack; a site with `level=room` gives its floor outside rooms; refused for `global` and `unplaced`). Answer: `{level, focus, trail, inventory_at, truncated, live, nodes, edges, notes}`. Nodes are places or devices (`kind`: site, room, area, rack, device, internet, unplaced, portal) with `drill`, `floor`, `size`, `mount`, `counts`, `health`; edges are aggregated per pair and `medium` (physical, tunnel, uplink for an Internet access, uplinked_to for a device uplink), `a < b`, rates in the a-to-b sense (`a_to_b_bps`, `b_to_a_bps`), with `links`, `kinds` (including `uplinked_to`), `confidence`, `capacity_mbps`, `oper`, `members` (at most 50), and `tunnel` or `uplink` details. An `uplinked_to` edge (ADR 0051, amendment of #185) has `toward` (`a`, `b` or `both`: the end the uplink devices are on), never a rate, a capacity or a live state, and members with empty ports and their own `toward`; such an uplink is listed only when both devices are readable and no readable port-level link joins them. At most 500 nodes and 2000 edges (`truncated`). Computed from the shared graph, at most 10 s behind a commit; only what the caller may read is listed (the Internet and uplinks only to a caller who reads them in every site). 400 on an unknown level or an id that does not fit it, 404 on an unknown place, 403 on an unreadable one |
| `GET /applications/map` | read | The applications and the links between them (ADR 0077). Query: `id` (one application: it, what it is linked to and the relations behind each link), `evidence` (`false` leaves the `relies_on` links out, default `true`), `filter` (`undeclared`: evidence without declaration; `unevidenced`: declaration without evidence; 400 for `undeclared` with `evidence=false`). Answer: `{applications, links, notes}`. An application has `id`, `name`, `display`, `domain`, `criticality`, `hosting`, `owner`, `instances` (count per environment), `health` (the worst its instances report), `links_in`, `links_out`. A link has `from`, `to`, `kinds` (count per relation type), `impact` (the strongest mode, empty for evidence only), `declared`, `evidence` (count per kind, from the current rows: not every source's claim), `level`, `confidence`, and on a focused map `members` (at most 50 of `members_total`: `type`, `from`, `to`, `source`, `confidence`, `attributes`). `notes.unresolved` counts the relations with one end in no application. Everything listed or counted is only what the caller may read. Computed from the shared graph, at most 10 s behind a commit. 404 for an `id` that is no readable application |
| `GET /impact` | read | What goes down or degrades if objects fail (ADR 0011), the REST form of the MCP `impact_analysis`. Query: `objects` (1 to 50 ids, comma separated), `anchors` (at most 50), `types` (affected types to list), `limit`, `offset`. Answer: `{failed, affected, down, degraded, down_by_type, degraded_by_type, total, limit, offset, items}`; an item has `id`, `type`, `display`, `state` (`down`, `degraded`), `rule`, `cause` (absent when it is not readable) and `depth`. The counts cover every affected object the caller may read; `types` filters `items` and `total` only. `relies_on` propagates nothing. 404 for a failed or anchor object that is unknown, unreadable or absent |
| `GET /topology/live` | read | The live overlay of the topology (ADR 0041): `{enabled, generated_at, stale, refresh_seconds, links: {<interface id>: {rx_bps, tx_bps, oper, util, speed_mbps, source, aggregated, members}}, sources}`. Read by the server from the configured metrics endpoint ([configuration](configuration.md#live-topology-overlay)), cached for `refresh_seconds` and shared by every caller; `stale: true` when the last refresh failed, with the last good values (or none). `util` is `max(rx, tx)` over `speed_mbps`, absent when the speed is unknown. An aggregate (LAG) without series of its own is the sum of its members (`aggregated: true`, `members`): the members are the `member_of` relations from an interface to an interface that `GET /relations?type=member_of` lists, with both ends' `parent_id` (the device) to group them by. Only interfaces the caller may read are listed; `sources` only for a caller who reads interfaces everywhere. `enabled: false` and nothing else without a `live` block. Nothing is stored |
| `GET /objects/{id}` | read | One object; `at=<RFC 3339>` for the state at a date |
| `GET /objects/{id}/provenance` | read | Source, confidence and age of each attribute |
| `GET /objects/{id}/history` | read | Values over time; `key` restricts to one attribute |
| `GET /objects/{id}/series/keys` | read | Which measurements of the object had a reading in a range (#167, ADR 0045): `from`/`to` as for `/series` (24 h by default, at most 366 days). Answers `{object_id, from, to, keys}`: the type's series attributes with at least one value valid in the range, current or withdrawn, sorted; `[]` when none |
| `GET /objects/{id}/series` | read | One measurement over time (ADR 0045): `key` (an attribute its type declares `series: true`, else 400 `not-a-series`), `from` and `to` (RFC 3339, the last 24 h by default, at most 366 days), `points` (buckets, 1 to 1000, 120 by default). Answers `{unit, from, to, step_seconds, points: [{t, avg, min, max}], truncated}`: `avg` is weighted by how long each value held in the bucket, a value still current holds until now, a bucket with no value is left out (a gap). `truncated: true` when the range held more than 50 000 readings: its end is missing |
| `GET /objects/{id}/faces` | read | A device drawn with its parts in place (ADR 0047): `{model, model_name, faces: [{face, image, width, height, layout_origin, spots: [{kind, name, x, y, w, h}]}], parts: [{part, kind, face, spot}], truncated}`. `faces` are the faces of the device's model that have an image (front first), `width`/`height` 0 and `spots` empty without a layout; `parts` are the device's parts (three levels down, 2000 at most, `truncated` beyond) the caller may read, not absent, of the kinds the faces have spots for, with the spot their name says or no `face`/`spot` when it says none ([rules](devicetypes.md#where-the-parts-sit)). Empty lists for an object without a model or a model without images |
| `GET /objects/{id}/device-type-candidates` | read | How sure the inventory is of a device's model, and the models it may be (ADR 0048): `{device, vendor, model, part_number, current: {model, slug, model_name, source}, library_match: {slug, model, how}, certain, reason, declared_by, sku_conflict, declarations: [{model, slug, source, last_seen}], candidates: [{slug, model, vendor, u_height, full_depth, airflow, front_image, rear_image, how, current, library_match}], can_choose}`. `reason` is what decided (`declared`, `sku`, `model`, `mounting`, `part_number`) or why it is not certain (`base`, `airflow`, `ambiguous`, `none`), see [devicetypes](devicetypes.md#how-sure-a-match-is-and-the-variants-a-person-can-choose). A person chooses by sending a partial batch that relates the device (by id) to the `device_type` (by `slug`) with `instance_of`: it wins over the library's match by name and survives later collections; a part number naming another chassis is `sku_conflict`, not applied. `can_choose`: the caller holds `propose` on devices in the device's site and on device models. 404 for an object that is not a device |
| `GET /objects/{id}/airflow` | read | The airflow check of a device (ADR 0049): `{device, rack, face, front_aisle, model, model_airflow, model_declared, device_airflow, parts: [{part, airflow}], check: {status, reason, airflow, airflow_from, intake, cold_face, warnings}}`. `status` is `ok`, `mismatch` (takes its air in from the hot aisle) or `unknown`; `reason` says why. 404 for an object that is not a device |
| `GET /objects/{id}/relations` | read | Relations now, or `at` a date |
| `GET /racks/{id}/contents` | read | The devices mounted in a rack, each with `position`, `face`, `model` (its `instance_of`), `u_height` and `full_depth` (from the model; when the model is unknown or has no height, `u_height` is the device's own, ADR 0039): what an elevation needs, in one call; also `model_name`, the device's `role` and `health`, `parts_health` (the worst `ok` / `warning` / `critical` among the device's parts the caller may read, absent parts left out, three levels deep) and `front_image` / `rear_image` (API paths of the model's face images, when the library has them). A device is listed only if the caller may read it, its model only if the caller may read the model. Ordered by position, unknown positions last, then by name. Pages. 404 for an object that is not a rack. `variant_uncertain` (with `variants`, their number) when the library is not sure which chassis the device is and nobody declared it; a declared model wins over the library's match (ADR 0048). Each item also carries `airflow`, the device's airflow check against the rack's `front_aisle` (same shape as the `check` of `GET /objects/{id}/airflow`, ADR 0049) |
| `GET /racks/{id}/removed` | read | The devices taken out of a rack (ADR 0053): those whose most recent `mounted_in` relation, across all racks, ended in this one and that have no open one. Each is a `/racks/{id}/contents` item (model, height, face drawings; `airflow` is not computed) with the `position` and `face` it had, `removed_at`, `removed_by` (the source whose placement ended) and the device's `status`. Newest first; `since` (RFC 3339) drops older ones; 20 by default, pages. A device the caller may not read is not returned. Same 403 and 404 as `/racks/{id}/contents` |
| `GET /objects/{id}/placement-history` | read | Where a device was mounted (ADR 0053): `rack` (with its `status`), `position`, `face`, `since`, `until` (absent for the current placement) and `source`. The current placement first, then the closed ones, the most recently closed first; 20 by default, pages. A rack the caller may not read is left out. 404 for an object that is not a device |
| `GET /device-types/{slug}/{face}` | read | The image of one face (`front`, `rear`) of a library model, or of the operator's directory (`devicetypes.extra_dir`): `image/png`, `image/jpeg` or `image/webp`, `Cache-Control: private, max-age=3600`, strong `ETag`, `304` on `If-None-Match`, `Content-Security-Policy: default-src 'none'; sandbox`. Library content, not inventory: any reader gets it. 404 when the model has no image of that face, 400 for another face ([device types](devicetypes.md#face-images)) |
| `GET /objects/{id}/timeline` | read | Changes that touched the object (`from`, `to`) |
| `GET /search` | read | `q` free text or TQL: counts per type first, then a page |
| `GET /whohad` | read | `key`, `value`, optional `at`: which objects had it |
| `GET /changes` | read | Change feed between `from` and `to` (optional `object`) |
| `POST /batches` | propose | Submit an `sdk.Batch`; 200 when applied, 202 when queued as a proposal |
| `POST /batches/preview` | propose | What the batch would do, nothing written |
| `GET /proposals`, `GET /proposals/{id}` | read | Proposals; a pending one carries a preview against the current state |
| `POST /proposals/{id}/approve`, `.../reject` | approve | Decide a pending proposal (409 if already decided) |
| `GET /discrepancies` | read | Declared versus observed, filters `status`, `kind`, `object`; the kinds are in [discrepancies.md](discrepancies.md) |
| `POST /discrepancies/{id}/accept` | approve | Accept the difference, with a reason |
| `GET /ui/themes` | admin | The console's look (ADR 0054): `{active, deployment_default, locked, builtins, themes}`; `active` and the entries name a theme by `builtin` or `sha256`; `themes` are the archives kept in the database (`sha256`, `name`, `title`, `version`, `size`, `origin` `upload` or `url`, `uploaded_by`, `uploaded_at`) |
| `POST /ui/themes` | admin | Upload an archive: the body is the zip itself (`Content-Type: application/zip`, 2 MiB at most, else 413). Validated like any theme; 422 `Invalid theme` lists every violation. 201 when new, 200 when already kept. Does not make it active. Audited |
| `PUT /ui/themes/active` | admin | Choose the theme: `{"builtin": "flat"}` or `{"sha256": "<64 hex>"}`. 404 when unknown, 409 `theme-locked` when the configuration is `locked`. Audited |
| `DELETE /ui/themes/active` | admin | Forget the choice (back to the deployment default). 204; 409 when `locked`. Audited |
| `DELETE /ui/themes/{sha256}` | admin | Delete a kept archive. 204; 409 `theme-active` for the one in force, 404 when unknown. Audited |
| `GET/POST /saved-queries`, `GET/DELETE /saved-queries/{name}` | read / propose | Saved queries; delete by the owner, or by an `admin` |

### Service desk

The routes of the desk ([ADR 0074](../adr/0074-service-desk-module.md)) need `desk.use` and are also
served on the portal listener. A server without a `desk` block answers them 404. The desk knows
people by the verified e-mail of their token: an API token is refused (403 `human-only`), and so
is a token exchanged for a person. `{id}` is a ticket identifier or its key (`REQ-000123`), and a
ticket the caller may not see is a 404.

| Method and path | What it does |
|---|---|
| `GET /desk/types`, `GET /desk/types/{type}` | The request types the caller may file, for themself or for somebody else (each with `category`, `keywords` by language and `general`), and `categories`: every declared category in display order, with `key`, `title`, `description`, `icon` and no type data, whatever the caller may file; one type with its form and choices |
| `POST /desk/tickets/preview` | What filing would do: title, amount, approval plan with who would hold each line. Writes nothing |
| `POST /desk/tickets` | File a ticket; the answer of a `file` field is a list of upload ids (201; 200 when the `idempotency_key` already filed the same request) |
| `GET /desk/tickets` | `scope=mine` (default: asked for or filed by the caller) or `visible`; `state` filters |
| `GET /desk/tickets/{id}` | The ticket: answers, approvals, tasks, comments, `attachments` (name, size, `sha256`, author, dates, `added_after_approval`: added after the first decision of a person) and `approval_digest` (what a decision taken now approves), `duplicates` (told to who may approve), and `allowed` / `blocked` (action and reason code). Wherever a ticket or its preview is served, `title_text`, `group_label` and `holder_label` give the title and the group names in each language of the definitions; `title` (English, as filed), `group` and `holder` are the keys and stored text |
| `POST /desk/tickets/{id}/comments` | A `public` comment, or an `internal` note by who works the ticket |
| `POST /desk/attachments?name=` | Upload: the bytes themselves as the body, 10 MiB at most (413 `attachment-too-large`; a body far over, 413 `too-large`). Kept as a pending upload of the caller, a person. The type is decided from the content, never from the name or `Content-Type`: PDF, PNG, JPEG or plain text, else 415 `attachment-type`. Over the daily quota (`desk.attachments.daily_quota_bytes`): 429 `attachment-quota` with `Retry-After`. Returns `id`, `name`, `media_type`, `size`, `sha256`; an upload nobody references is purged after 24 hours |
| `POST /desk/tickets/{id}/attachments` | `{"uploads": [ids]}`: attach pending uploads of the caller to a ticket they see, as whoever may comment does (201, the ticket). An unknown, foreign or already used upload and a ticket the caller may not see are the same 404; a ticket over 25 MiB is 422 `attachment-ticket-full` and the upload stays pending; a closed, resolved, rejected or cancelled ticket is 409 `attachment-closed` |
| `GET /desk/tickets/{id}/attachments/{attachment}` | The file, for whoever sees the ticket, always as a download: `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, the type found at upload. Anybody else, and an unknown id, get the same 404 |
| `POST /desk/tickets/{id}/cancel` | Withdraw: the requester only |
| `GET /desk/approvals` | The approval lines the caller may decide now |
| `POST /desk/tickets/{id}/approvals/{approval}/decision` | `verdict` `approve` or `reject` (with a `reason`). Only a signed-in person: anything else is 403 `human-only`. `digest` (optional) is the `approval_digest` of the ticket the person read; when a file was added since, 409 `decision-changed` and nothing is recorded |
| `GET /desk/tasks` | The work queue: unfinished tasks of the caller's groups, with what may be done on each |
| `GET /desk/tickets/{id}/tasks/{task}/handoff` | The exact text that sending an external task hands to its provider, and its `digest`. Writes nothing |
| `POST /desk/tickets/{id}/tasks/{task}/send` | `digest` of the text read, `reference` when already known. A signed-in person only; 409 `handoff-changed` when the text is no longer that one |
| `PUT /desk/tickets/{id}/tasks/{task}/reference` | The reference the provider gave, or its correction |
| `POST /desk/tickets/{id}/tasks/{task}/complete` | Record a task as done (`note`); the last one resolves the ticket |
| `POST /desk/tickets/{id}/reopen` | `resolved` → `in_progress` within 7 days (409 `reopen-window-closed`), with an optional public `comment`: the requester or who works the ticket |
| `POST /desk/tickets/{id}/resolve` | Resolve a ticket with no unfinished task (409 `tasks-pending`), such as a reopened one or an incident without tasks |

Administration needs `desk.admin` and is served on the main listener only:

| Method and path | What it does |
|---|---|
| `GET /desk/admin/definitions` | The definitions in force, and what the directory of this server holds: `in_force`, `pending`, `refused` (with why) or `unset` |
| `POST /desk/admin/definitions/reload` | Activate the directory. A signed-in person only; 422 `definitions-refused`, 409 `no-definitions-directory` |
| `POST /desk/admin/tickets/{id}/approvals/{approval}/reassign` | Move a requested approval line to another `group`, with a `reason` kept as an internal note. A signed-in administrator who is neither requester nor filer |
| `GET /desk/admin/identities` | Accounts presenting an address another account holds ([ADR 0081](../adr/0081-desk-identity-binding.md)) |
| `POST /desk/admin/identities/confirm` | Give an `email` to a `subject` in conflict for it. A signed-in administrator, for somebody else |

## Writes go through the engine

The API never writes the inventory itself: `POST /batches` hands an `sdk.Batch` to the
reconciliation engine, which decides to create, update, propose or flag.

- **The source comes from the credential, never from the body.** A user's batch is attributed to
  `user:<subject>` and is forced to `declared` confidence, whatever confidence the batch or its
  objects claim (a person declares; only collectors observe, and a person must not outrank a
  collector by saying so). A machine token's batch is attributed to the source the token is bound
  to. A token without a source gets 403. Whatever `source` the body claims is overwritten.
- Objects and relations are checked one by one against the caller's rights (type, and site for a
  grant limited to sites); one refused object refuses the whole batch (403), nothing is applied.
- Attributes with a sensitive name are refused at the door (400 `secret-attribute`).
- `withdraw_omitted` (a full-scope declared batch that is the whole of what its source declares,
  [ADR 0071](../adr/0071-application-catalog.md)) is refused from a person (400): one call would
  retire everything the person declared on other objects. A token bound to its own source may
  send it.

## Authentication, authorization, audit

There is no anonymous mode: `api.New` returns an error without an `Authorizer` and an `Auditor`.

```go
type Authorizer interface {
    Principal(r *http.Request) (Principal, error)
    Allow(p Principal, action, objType, site string) bool
}
type Auditor interface {
    Record(ctx context.Context, e AuditEntry) error
}
```

- `Principal` fails with `ErrAuthUnavailable` (wrapped: the token store or the identity provider
  does not answer) → 503 `auth-unavailable` with `Retry-After`; any other error → 401 with
  `WWW-Authenticate: Bearer`.
- Every handler first asks `Allow(p, action, "", "")` (does the caller hold the action at all),
  then `Allow(p, action, type, site)` for each object it reads or writes. An empty `site` means
  unknown: a grant limited to sites must not match it. The site of an object is found through its
  parents, or for a device the rack it is mounted in; an object in two sites is unknown.
- A batch is checked on every object it touches: its objects, and the two ends of each relation
  and unrelation (parents included). An end designated by id counts with the type and site stored
  for that id, not the type the caller wrote. A denied end is a 403, like a denied object.
- Actions: `read`, `propose`, `approve`, `admin`.
- Every mutating call is recorded once with its outcome (`ok`, `denied`, `error`): batch
  submission, proposal approval and rejection, discrepancy acceptance, saved-query creation and
  deletion. A refusal at the first gate is recorded too. Reads and previews are not. A failing
  auditor is logged and does not undo a mutation that already committed.
- `StaticAuthorizer` and `MemoryAuditor` exist for tests and development only (plain tokens in
  memory, no expiry). Production uses `internal/auth` and `internal/audit` (later PRs).

## Errors

Every failure, including an unknown path and a wrong method, is an RFC 9457 problem
(`application/problem+json`) with `type` (`urn:trica:problem:<slug>`), `title`, `status`,
`detail` and `instance`.

| Status | Slug | When |
|---|---|---|
| 400 | `invalid-request`, `invalid-query`, `invalid-batch`, `secret-attribute` | Bad parameter, bad TQL, a batch the SDK or the engine refuses |
| 401 | `unauthenticated` | No valid credential |
| 403 | `forbidden`, `sensitive-attribute`, `human-only` | The action or the object is not allowed; a query on a sensitive attribute; a proposal decided by something else than a person, with `auth.human_only_decisions` |
| 404 | `not-found` | Unknown object, proposal, saved query or path |
| 405 | `method-not-allowed` | With an `Allow` header |
| 409 | `conflict`, `name-taken` | Proposal already decided; saved query exists; a rename or a creation gives a site, room or rack the name a sibling already carries (ADR 0067) |
| 413 | `too-large` | Body over 8 MiB |
| 422 | `rejected` | A well-formed batch the engine refuses: `observed_at` too old, or a value or relation type the schema refuses from a `user:` or `token:` source (ADR 0005); nothing applied |
| 500 | `internal` | The cause is logged, never returned |
| 503 | `auth-unavailable` | The credential could not be checked (token store or identity provider down); with `Retry-After` |

The service desk adds: 403 `identity-incomplete`, `identity-conflict`, `not-allowed`, `not-eligible`; 409
`already-decided`, `not-requested`, `invalid-transition`, `stale-version`, `idempotency-reuse`,
`handoff-changed`, `no-definitions`, `reopen-window-closed`, `tasks-pending`,
`no-definitions-directory`; 422 `invalid-form` (with `errors`, one `{field, message}`
per answer), `no-approval-route`, `unknown-type`, `definitions-refused`.

A panic in a handler is a 500 problem; the process keeps serving.

## Pagination

Every list answers `{"items": [...], "total": N, "limit": N, "offset": N}`. `limit` is 1 to 1000
(default 50), `offset` is 0 or more; anything else is a 400, never a silent clamp. `total` is the
size of the whole result for the caller, not of the page. Lists that are post-filtered by rights
(`/changes`, `/whohad`, `/relations`, history, relations, discrepancies) scan at most 5,000 candidates (200 for
`/whohad`) and say `truncated: true` when the cap was hit.

## What the API never returns

- No credential: an attribute whose name marks a secret (`password`, `passwd`, `passphrase`,
  `secret`, `token`, `credential`, `private_key`, `api_key`, `community`, `psk`, and the
  variants) is removed from objects, history, search results, discrepancies and proposals, and
  cannot be queried, sorted on or written. The rule is on the name, so it over-approximates on
  purpose; a test checks that no built-in attribute trips it.
- No credential of a collector's target: `GET /collectors/...` shows the address with URL credentials
  cleaned (`https://***@host`), an option of a secret kind or named like a secret as its reference
  (`file:`, `env:`) or `[redacted]`, never as a value, and the username and the secret reference
  only to a caller holding `admin`. Health texts are cleaned the same way. A test sweeps these
  paths with a password, a URL credential and a secret option in the targets.
- No id of an object the caller may not read, in the change feed: a relation change on a readable
  object stays in `/changes`, but its `other_id` is blank when the caller may not read the other
  end (by type or by site). The change is kept, only the id is redacted.
- No id of a parent or a site the caller may not read: `parent_id` and `site_id` are left out of
  an object (`/objects/{id}`, its `?at=` state, `/objects`, `/search`, `/faces`, the ends of
  `/relations`, and the MCP tools), which is itself returned as usual.
- No former or new parent the caller may not read, in the history, provenance and timeline of an
  object and in `/changes`: the entry stays, without the id.
- A caller who cannot read all types does not learn object ids from a batch result: `objects` and
  `touched` are empty for them.
  In the planned changes they are shown (preview, batch, proposal, approval), the other end of a
  relation and the parent of a move are left out when they may not read them.
- Error answers do not carry driver or panic messages; the access log has no query string and
  no token; every answer has `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.

## Limits of this version

- List endpoints (`/objects`, `/search`) are limited to types the caller may read in every
  site: a caller whose rights are limited to some sites reads by id (and gets history, relations,
  `/whohad`, `/changes`, discrepancies filtered per object), but cannot list.
- A free-text search could match a custom searchable attribute whose name is sensitive (the
  query is refused only when it names the attribute).
- The server rate-limits per principal (`auth.rate_limit`; over it, a 429 problem with `Retry-After`) but has no CORS and no
  TLS (a reverse proxy or an ingress terminates it).
- A batch result may carry warnings with status 200: the engine downgrades a value that does not
  fit its kind, or an unknown relation type, to a warning instead of refusing the batch.
- Approval is not four-eyes: the submitter of a proposal may approve it if they hold `approve`.
