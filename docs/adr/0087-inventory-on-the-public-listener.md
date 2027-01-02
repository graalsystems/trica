# ADR-0087: The inventory is read on the public listener, behind sign-in, role and a second factor

- **Status**: accepted (2027-01), amends 0079
- **Concerns**: `internal/api`, `internal/auth`, `internal/wiring`, `internal/server` (configuration), `internal/web`, ADR 0013, ADR 0079, ADR 0080

## Context

ADR 0079 kept the inventory off the portal listener: the console, reachable from the private
network only, was the one place to read it. Somebody who handles tickets goes back and forth
between two sites. The requester decided that the inventory is reachable from the Internet, at
the portal's address, for signed-in people who hold a role that reads it.

## Given up

- **The private network as a condition.** What protects the inventory is now the sign-in, the
  role and a strong proof, checked by the server on every request.
- **"Rate limiting and refusal auditing are those of the main listener."** The public listener
  has limits and a journal of its own for the inventory (below).

## What replaces it

- **D1, a declared list, path by path.** Each `GET` route of the inventory that is public is
  marked `Portal` and `Inventory`, and its path is in `PortalPaths()` (`template` entries, a
  `{name}` segment matching one segment). A route added later is not public until somebody
  marks it and declares it; `TestPortalRoutesMatchTheDeclaredPaths` fails otherwise. The list
  is static: a runtime switch answers 404 on these paths when `http.portal_inventory` is absent.
- **D2, actions.** Offered on the public listener: reading the declared paths (role `read` and
  a strong proof) and desk use, as today. Not offered (404, the page says "do this on the
  private console"): proposing (`POST /batches`, `/batches/preview`, saved queries), approving
  or rejecting a proposal, accepting a discrepancy (a stolen session must not write or decide
  what the inventory says); listing proposals, discrepancies, saved queries, `whohad`,
  `changes`, `topology/live`, `health/collection`, collectors, `device-type-candidates`,
  `openapi.json` (bulk or operational views); administering the desk, themes, collectors and
  API tokens; ingestion, MCP, metrics and probes (machine surfaces, always 404).
- **D3, strong authentication.** `http.portal_inventory` gives the claim (`acr` or `amr`) and
  the accepted values, read from the access token the API receives, an optional `max_age`
  (`auth_time`), and `max_token_lifetime` (default 15 min, at most 1 h). It requires
  `http.portal_addr` and `interactive_clients`. Absent: the inventory is not served. The
  identity provider must put the claim in the access token; if it does not, the inventory is
  refused, not opened.
- **D3b, wiring.** The portal API server is given the graph cache, the device-type library and
  images, and `MapMaxStale`; not `Live`, `Collectors`, `Themes`. The graph cache is lazy and
  the portal role starts no refresh and listens to no commit, so ADR 0080's "no background
  work" holds. Nothing would ever mark the cache stale, so a request that reads a map reloads
  the graph when the last reload is older than `MapMaxStale` (10 s): a commit reaches the
  portal's maps within that delay, on a request, at the cost of one reload per delay under
  traffic.
- **D4, order of checks.** Off list 404; no credential or API token 401 (the authorizer has no
  token store); not an interactive person 401; no global `read` 403 `forbidden`, one body for
  every path and id, before any lookup; strong proof missing or wrong, or a token that lives
  longer than `max_token_lifetime`, 403 `strong_authentication_required` with `acr_values` and
  `max_age`; the inventory limiter 429; the handler. "Holds read" is `Allow(p, read, "", "")`:
  a read limited to some types or sites is not enough on this listener and is refused like no
  role, so the answer reveals nothing about an object, whether it exists or not. The private
  listener is unchanged.
- **D5, limits.** Search, the list of objects, the list of relations and impact: two buckets,
  per person and per client address (`X-Forwarded-For` believed from `http.trusted_proxies`
  only), both consumed after every check above. 429 `rate_limited` with `Retry-After`. `limit`
  is clamped to `max_page`.
- **D6, journal.** `inventory.read` (object id) for object, provenance, history, series,
  timeline and placement-history; `inventory.search` with the count and a SHA-256 prefix of the
  query, never its text. A failure to record is logged, not fatal.
- **D7, headers.** A content security policy, `Referrer-Policy: no-referrer`, `nosniff`, HSTS on
  every answer; `no-store` and `Vary: Authorization` on every `/api/` answer.
- **D8, sessions.** `max_token_lifetime` is enforced server side; roles come from the token at
  each request, so a role withdrawn at the identity provider ends at the next renewal.

## Alternatives

- **Keep the inventory private**: leaves two sites; rejected by the requester.
- **VPN only**: does not serve a phone or a link opened in a chat application.
- **The proxy decides**: one misconfigured rule publishes everything; the list is in the
  product, the port is the barrier (ADR 0079).

## Consequences

- A stolen session reads the inventory for at most `max_token_lifetime`, at the limited rate,
  and leaves a journal. It cannot write.
- A ticket can be filtered by an object id (`GET /desk/tickets?object=`), answered 403 without
  `read`. The filter scans `desk_tickets.form` inside the caller's visibility clause; an index
  is a follow-up if it measures slow. The filter needs `read` but not the strong proof: it
  reveals only tickets the caller can already see (D2: desk pages do not require the proof).
- **A tab in a chat application, later**, needs `frame-ancestors` for the chat host (today
  `'none'`), a sign-in in a pop-up rather than a redirect, and storage that works in a
  partitioned frame. Nothing here prevents it.
