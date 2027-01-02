# Security reference: authentication, authorisation, audit

Decisions and their reasons: [ADR 0013](../adr/0013-authentication-and-audit.md). Code:
`internal/auth`, `internal/audit`, assembled by `internal/wiring` (ADR 0025, ADR 0034).

## Mounting order

The server mounts, on `/api/v1/` and on `/mcp`:

```go
audit.NewMiddleware(auditLog, audit.Options{RefusalsOnly: true})( // outermost: 401, 403, 429
    limit(limiter, authorizer,                                      // authenticates, then 429 per principal
        handler))                                                   // 401/403 itself; records its own calls
```

The API and the MCP server authenticate, authorise and record their calls themselves, through
`api.Authorizer` and `api.Auditor`, with the domain action (`proposal.approve`,
`mcp.tool.search`). The middleware records what they cannot see: the refusals answered in
front of them, and a 401 or a read's 403 they do not record. A request whose handler recorded
an entry gets none from the middleware.

A server built from the libraries alone mounts them this way:

```go
chain := audit.Middleware(auditLog, logger)(      // outermost: sees every refusal
    auth.Middleware(authenticator)(               // 401 without a valid bearer
        limiter.Middleware(                       // 429 per principal
            mux)))                                // routes wrapped in auth.Require(action)
```

`auth.Require(auth.ActionPropose, scopeFn)` guards a route; `scopeFn` returns the object type
and site the request touches. Without one, a request with no type and no site is refused to any
type- or site-restricted principal. A handler that only knows the object after loading it calls
`auth.Authorize(ctx, action, type, site)`. `audit.Annotate(ctx, key, value)` adds a field to the
entry recorded for the request.

**The site of an object** (what a grant limited to some sites is matched against) is decided in one
place, `internal/place`: the site of its parent; for a device, the site of the rack it is mounted
in; for a device in no rack, the site of the site, building or room a person placed it in
(`located_in`, [ADR 0058](../adr/0058-placing-devices-outside-racks.md)). A rack wins over a place.
An object with no site, or whose places lie in two different sites, has none, and a site-limited
grant does not match it. The engine surfaces the disagreement as a `location_conflict` discrepancy ([ADR 0061](../adr/0061-location-conflict-discrepancy.md)); a site-limited reader does not see a `sites` or `racks` one, as the device has no site for them.

## Credentials

A request carries `Authorization: Bearer <credential>`. The query string is never read.

| Credential | Recognised by | Principal |
|---|---|---|
| API token | starts with `trica_` | `token:<id>` |
| OIDC JWT (ID or access token) | anything else | `user:<sub>` |

A missing, malformed, expired, revoked or unverifiable credential gets `401` with
`WWW-Authenticate: Bearer`; the reason goes to the audit entry, not to the client. If the
identity provider or the database cannot be reached, the answer is `503`, never a pass.

### API tokens

Format: `trica_<id>_<secret>`. `<id>` is the row id, `<secret>` is 256 random bits in unpadded
base64url (43 characters). The server stores only `sha256(secret)` and shows the full value
once, at creation. Treat it like a password: the `trica_` prefix exists so secret scanners can
find a leaked one.

| Property | Meaning |
|---|---|
| scopes | `read` allows `read`; `write` allows `read` and `propose`; `admin` allows the four inventory actions; `desk` allows `desk.use` ([below](#agents-of-the-service-desk)) |
| types, sites | optional: the token can only touch these object types and sites; empty = no restriction |
| expiry | optional; the token is refused from that instant |
| revocation | takes effect on the next request |
| `last_used` | refreshed at most once a minute |
| owner roles | the creator's roles when the token was created |
| source | optional: the source its batches are attributed to (`kind:name`, not `user:`, `agent:` or `desk:`); default `api:token-<id>` ([ADR 0028](../adr/0028-token-bound-source.md)) |

A scope is a ceiling, never an extension. A token is allowed an action only if its scopes allow
it **and** its owner roles grant it. Creating a token whose scope needs an action the creator's
roles cannot perform is refused. Only a user, not a token, can create a token.

#### Agents of the service desk

A software agent of the service desk holds a token of the `desk` scope:

```bash
trica token create --name desk-clerk --owner alice --roles requester --scopes desk \
  --source mcp:desk-clerk --expires 2160h
```

- The token is for the desk's MCP endpoint only: the REST API and `/mcp` answer 403.
- It takes no other scope and no type or site restriction, it must expire, and it must be bound
  to a source. The groups of the desk's definitions that list this source in `sources` are the
  agent's; an approval or fallback group takes no source.
- It never files, decides, sends to a provider, cancels or does a task: those are a person's.
- It sees the tickets of the types whose `agents.mode` is `analysis` or `act`, and among them
  those its groups handle, watch or have a task on.

#### Minting the first token

A fresh deployment has no credential, and nobody to sign in through OIDC yet: the first token
comes from the command line, run next to the server (`kubectl exec`, `docker compose exec`, or a
Job; see [getting started](../getting-started.md#first-credentials)).

```bash
trica token create --name claude-code --owner alice --roles admin --scopes write \
  [--types device,rack] [--sites paris-1] [--expires 720h]   # the token alone on stdout
trica token list                                            # no secret, no hash
trica token revoke --id 7                                   # marks revoked_at, keeps the row
```

- **Who may run it.** Whoever can run `trica` against the database. The command does not
  authenticate anyone: it reads the database URL (`TRICA_DATABASE_URL` or `database.url_file`),
  and whoever holds that URL, or can `kubectl exec` into the pod, can already read and change
  every table, tokens included. Protect that access (cluster RBAC, the Secret holding the URL) as
  you would the database itself. The audit log does not record the `token` and `enrol` commands; the
  token row records its owner and creation time. `trica source retire` is recorded (actor `cli`).
- **The owner is a name you give.** `--owner` is a subject (stored as `user:<owner>`, the same
  form an OIDC user has), `--roles` its roles. The roles must exist in the policy the server
  loads (`auth.policy_file` and `auth.group_roles`, the same code path): an unknown role is
  refused. The ceiling above applies: `--scopes admin` with roles that cannot `approve` and
  `admin` is refused, nothing is stored.
- **The secret.** Printed once, alone, on stdout (metadata goes to stderr), so
  `TOKEN=$(trica token create ...)` works. It is never logged and never in an error. Only its
  SHA-256 is stored: a lost token cannot be recovered, revoke it and create another.

### OIDC

| Setting | Meaning |
|---|---|
| `Issuer` | exact `iss`, an https URL; discovery at `<issuer>/.well-known/openid-configuration` |
| `Audience` | accepted `aud` values (at least one) |
| `Algorithms` | subset of `RS256`, `ES256` (both by default); nothing else can be enabled |
| `GroupsClaim` | claim holding the groups, string or array; `groups` by default |
| `GroupRoles` | group to roles, from the policy file's `group_roles` |
| `Leeway` | clock skew tolerated on `exp`, `nbf`, `iat`; 30 s |
| `MinRefreshInterval` | minimum time between JWKS refreshes caused by unknown `kid`s; 30 s |

Required in the token: `kid` header, `sub`, `exp`; `iss` equal to the issuer; `aud` containing
one accepted value. `nbf` and `iat` are checked when present. The JWKS is fetched on first use
and when a token carries an unknown `kid` (key rotation), at most once per
`MinRefreshInterval`; a refresh replaces the cached set. Discovery runs at start; if the issuer
does not answer, it is retried when a JWT arrives, at most once per `MinRefreshInterval`, and the
JWT gets a 503 until it succeeds ([ADR 0031](../adr/0031-oidc-issuer-down-at-start.md)).

## A person or a program

A JWT of your issuer is a "user" to the API whether a person signed in or a program obtained it
(client credentials, token exchange). `auth.oidc.interactive_clients` names the clients where a
person signs in by hand, and a token is *interactive* only when all of these hold:

- its `email` claim is verified (`email_verified` is `true`);
- it was issued to one of those clients: its `azp` claim or, without one, its only audience;
- it carries no `act` claim (nobody acts for the subject);
- its `scope` (or `scp`) does not include `offline_access`.

An API token is never interactive. The rule exists for the actions only a person may perform.
One asks for it today, when you turn it on: with `auth.human_only_decisions: true` (off by
default), approving or rejecting an inventory proposal needs an interactive caller, so that no
automation holding the `approve` action can accept what another program proposed. Accepting a
discrepancy and submitting a batch are not decisions on a proposal and are unchanged.

With at least one interactive client, a token recognisable as an ID token (`typ: ID`, `at_hash`
or `c_hash`) gets a 401. A provider that marks its ID tokens with none of these is protected by
`auth.oidc.audience` alone: keep the web client id out of it where the provider allows.

What the rule does not cover: it trusts your identity provider. Do not let users edit their own
e-mail address, keep `offline_access` away from the interactive clients, and do not register an
interactive client that a program can obtain tokens for.

## Roles and actions

| Action | Meaning |
|---|---|
| `read` | query the inventory, history, discrepancies |
| `propose` | submit a batch; the reconciliation policy applies it or queues it as a proposal |
| `approve` | approve or reject a pending proposal |
| `admin` | administer tokens, schema overlay, policy |
| `desk.use` | use the service desk ([ADR 0074](../adr/0074-service-desk-module.md)): the [desk routes](api.md#service-desk) |
| `desk.admin` | administer the service desk: see every ticket, reload the definitions, reassign an approval line |

The only token scope that grants a desk action is `desk`, and it grants `desk.use` alone. A role that holds a desk action cannot be limited to types or sites.

| Default role | Actions |
|---|---|
| `viewer` | `read` |
| `operator` | `read`, `propose` |
| `admin` | `read`, `propose`, `approve`, `admin` |
| `requester` | `desk.use` |
| `desk-admin` | `desk.use`, `desk.admin` |

No role, an unknown role, an unknown action or a nil policy means **deny**.

### Policy file

```yaml
roles:                       # added to, or replacing, the defaults
  site-operator:
    actions: [read, propose]
    types: [device, interface]   # optional restriction
    sites: [paris-1]             # optional restriction
group_roles:                 # OIDC group -> roles
  trica-admins: [admin]
  paris-ops: [site-operator]
```

Unknown fields, unknown actions, a role without actions and a group mapped to an undefined role
are load errors.

## The portal listener

`http.portal_addr` opens a second listener for the portal face of the server (ADR 0079). It
serves what is declared, and answers 404 to the rest, whatever the method: no console page, no
inventory API, no MCP, no probe, no metric. `trica desk paths --json` prints the list:

| | paths |
|---|---|
| exact | `/`, `/portal`, `/oidc/callback`, `/ui-config.json`, `/favicon.svg`, `/api/v1/me` |
| prefix | `/portal/`, `/assets/`, `/theme/`, `/api/v1/desk/` |
| template (`{name}` is one segment) | the read-only paths of the inventory, below |
| refused under a prefix | `/api/v1/desk/admin/` |

It authenticates through OIDC only: an API token is answered 401, whatever its role. A proxy
that publishes the portal routes these paths, and only these, to the portal port: the list and
the port are two separate barriers, and a test of the deployment can compare its routes with
the list. The listener is plain HTTP, like the main one: terminate TLS in front of it. The
API of the portal is `GET /api/v1/me`, the [desk routes](api.md#service-desk) and, when
`http.portal_inventory` is set, the reading of the inventory.

### The inventory on the portal listener

ADR 0085 amends ADR 0079: the private network is no longer a condition of reading the
inventory. What protects it is checked by the server on every request, in this order; the
first that fails answers.

1. The path is on the declared list (`GET` only, path by path): `/api/v1/schema`, `/api/v1/schema/types/{type}`, `/api/v1/objects`, `/api/v1/objects/{id}` and under it `provenance`, `history`, `series`, `series/keys`, `relations`, `placement-history`, `faces`, `airflow`, `timeline`; `/api/v1/relations`, `/api/v1/search`, `/api/v1/topology/map`, `/api/v1/applications/map`, `/api/v1/impact`, `/api/v1/racks/{id}/contents` and `removed`, `/api/v1/device-types/{slug}/{face}`. Anything else
   is 404, never 405: MCP, metrics, probes, the ingestion of batches, proposals and their
   decisions, the administration of tokens, collectors, themes and the desk, and the views that
   are bulk or operational (`whohad`, `changes`, `topology/live`, `health/collection`,
   `device-type-candidates`, `openapi.json`, saved queries, discrepancies). To propose, approve
   or administer, use the private console. Without `http.portal_inventory`, every inventory
   path is 404 (the list does not change).
2. A credential that is a person signed in through the identity provider to an interactive
   client: an API token, an administrator's too, and a program's token are 401.
3. The role: the caller holds `read` **globally**. A read limited to some types or sites is not
   enough here and is refused like no role, before any lookup, with one body for every path and
   every id: the answer says nothing of whether an object exists.
4. A strong proof, read from the access token: `http.portal_inventory.claim` (`acr` or `amr`)
   holds an accepted value; with `max_age`, `auth_time` is present and recent; the token lives
   at most `max_token_lifetime` (`exp - iat`, `iat` required). Otherwise 403 with
   `code: strong_authentication_required` and `acr_values`, `max_age`. The identity provider
   must put the claim in the access token; if it does not, the inventory is refused, not opened.
5. For search, the lists of objects and relations, and impact: a bucket per person and a bucket
   per client address, both past → 429 `rate_limited` with `Retry-After`. `limit` above
   `max_page` is lowered to it, and the answer says which `limit` was applied. The address is
   the peer's unless the peer is in `http.trusted_proxies`: set it, or every caller shares the
   proxy's address.

The roles come from the token at each request, so a role withdrawn at the identity provider
ends at the next renewal, at most `max_token_lifetime` later. Reads of an object are journaled
(`inventory.read`, with the object id) and so are searches (`inventory.search`, with the
count and a prefix of the SHA-256 of the query, never its text); a refusal is journaled with
its reason (`inventory.refused`). Every answer carries a content security policy,
`Referrer-Policy: no-referrer`, `nosniff` and HSTS; an `/api/` answer is `no-store` and
`Vary: Authorization`, so a shared proxy keeps none. In the portal role, the graph of the maps
is reloaded by the requests that read it, at most every 10 s, as no commit notifies it.

### The portal role

With `role: portal` (ADR 0080; chart: `portal.deployment.enabled`) the portal runs in a
process of its own. It needs the database URL, `auth.oidc` and `http.portal_addr`; on
`http.addr` it serves `/healthz`, `/readyz` and `/metrics` only, which nothing but the
kubelet or a scraper should reach. It runs no transport, collection, live layer nor
background work, and refuses to start on a configuration that asks for them. It applies no
migration and is ready once the server has.

It still holds the database URL, the same as the server's: a portal taken over reads and
writes the whole database, though it holds no CA key, collector credential or cluster token.

## Rate limiting

A token bucket per principal (per client address for an unauthenticated request): `burst`
requests at once, refilled at `rate` per second. An empty bucket gets `429` with `Retry-After`
in whole seconds. On the API the 429 is a problem (`urn:trica:problem:rate-limited`).

### Client address behind a proxy

The client address is the peer's, and `X-Forwarded-For` is ignored, unless the peer is in
`http.trusted_proxies`. Then the header is read from its end, skipping addresses that are
themselves trusted proxies: the first other one is the client. What stands before it was
written by the client and is never read. `X-Real-IP` and `Forwarded` are not read.

Behind a reverse proxy with no trusted range, every unauthenticated caller shares the proxy's
bucket. List only the proxies' own addresses: any host inside a trusted range can name itself
whatever it likes.

## Themes

A theme is configuration, not user content, but it is validated as if it were not: archive and
file limits counted on bytes read, path rules, no symlink, content checked by type (magic bytes,
an SVG sanitiser, a CSS scanner that refuses `@import`, remote `url()` and escapes), and the
contrast of its palette. `/theme/...` is public (the sign-in page is themed) and serves only files
a validated theme references, under a sandboxing policy; the page's Content-Security-Policy is
unchanged. A theme that fails never stops the server. See [themes](themes.md), ADR 0054.

Choosing and uploading a theme (`/api/v1/ui/themes`) needs the `admin` action and is audited. An
upload is a raw zip bounded at 2 MiB by its own limit, validated before it is stored; a remote
theme (`web.theme.url`) is `https` only, pinned by a mandatory SHA-256 checked before parsing,
fetched once with a timeout and a size limit, and never followed to a non-`https` address.
`web.theme.locked` keeps the console's page from overriding the deployment's choice.

## Audit log

Every mutating request (not GET, HEAD, OPTIONS) and every denied request (401, 403, 429) of a
principal is recorded once the response is decided (the sampling below is the exception); with `RefusalsOnly` (what the server mounts), the
denied ones only, the handlers recording their calls. A request whose handler appended an
entry with the request's context gets no second one. A principal's 429 is recorded once per
`audit.rate_limited_every` (one minute); the next entry of that caller counts the others in
`details.suppressed`, and a count no entry will carry is logged when the caller is forgotten.

The log is chained and never purged, so requests that did not authenticate (no credential, a bad
one) cannot each add a row: their refusals (401, 403, 429) are recorded once per status, client
address (an IPv6 /64 counts as one) and period, and no more than 20 per period and replica, all
addresses together. The next entry counts the repeats in `details.suppressed` and what the cap
left out in `details.suppressed_over_cap`; `trica_audit_anonymous_refusals_total{status}` counts
every one of them. Under a flood the log therefore holds a sample, not every address: alert on
the counter, and read the addresses in the ingress logs.

| Field | Content |
|---|---|
| `at` | time, UTC, microseconds |
| `actor` | `user:<sub>`, `token:<id>`, or `anonymous` |
| `action` | `http.<METHOD>` |
| `target` | request path (no query string) |
| `outcome` | `success`, `denied` (401/403/429), `failure` (other 4xx/5xx) |
| `request_id` | `X-Request-Id` if it matches `[A-Za-z0-9._-]{1,64}`, else generated; echoed in the response |
| `details` | `method`, `status`, `remote`, `reason` (for refusals), handler annotations |

No secret is stored: the value of any details key containing `password`, `secret`, `token`,
`authorization`, `apikey`, `privatekey`, `credential`, `cookie`, `bearer` or `session` is
replaced by `[REDACTED]`, as is any string value that looks like a trica token, a JWT or a
bearer header. No header is recorded.

### Verification

`hash = sha256(prev_hash || canonical(at, actor, action, target, outcome, request_id, details))`;
the first entry chains from 32 zero bytes. `audit.Log.Verify(ctx)` reads the chain in one
snapshot and returns the number of entries checked, the first broken link (entry id and
reason) if any, and the head (id and hash):

- *content does not match its hash*: the entry was modified;
- *previous hash does not match the preceding entry*: an entry was removed, inserted or
  reordered before this one. A modified entry whose hash was recomputed is reported at the
  entry after it.

Record the head `Verify` returns somewhere the database's writers cannot reach, and compare it
on the next run: that is the only way to notice that the last entries were truncated, or that
the whole tail was rewritten consistently.

The server does it every `audit.anchor_interval` (five minutes, every replica): it logs
`audit chain head` with `head_id` and `head_hash`, and publishes `trica_audit_head_id`. An
entry anchored at the previous read that is gone or has another hash (entries appended after a
truncation do not hide it) is logged as an error and counted in
`trica_audit_head_regressions_total`. Alert on that counter, or on the
gauge decreasing; keep the logs where the database's administrators cannot edit them. The
anchor does not protect against whoever controls the server's process
([ADR 0034](../adr/0034-refusals-audit-and-head-anchor.md)).

The database also refuses UPDATE, DELETE and TRUNCATE on `audit_log`.
