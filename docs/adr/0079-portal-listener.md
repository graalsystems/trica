# ADR-0079: The portal has a listener of its own, with a declared list of paths

- **Status**: accepted (2026-12); amended by [0085](0085-inventory-on-the-public-listener.md)
- **Concerns**: `internal/api`, `internal/wiring`, `internal/server` (configuration), `charts/trica/`, ADR 0018, ADR 0025, ADR 0074

## Context

The service desk (ADR 0074) is used by people who have no business with the inventory, and
its portal may be given a name they reach from places the console is not reachable from. The
process behind that name also serves the console, the inventory API, MCP, the probes and the
metrics, and takes API tokens.

Telling the two apart by host name leaves the decision to whatever writes the `Host` header
and to every proxy in front being configured as expected: one mistake publishes everything.

## Decision

- **A second listener**, `http.portal_addr`, serves the portal and nothing else. Which face a
  request reaches is decided by the port it arrives on, never by a host name. It is opened by
  a component in its `Run`, like the transport (ADR 0025); the main listener is unchanged.
- **API**: the route table marks the portal routes (`Portal`): `GET /api/v1/me` and
  `/api/v1/desk/`, never `/api/v1/desk/admin/`. A test keeps the marks and the declared list
  in step, so a new route is not on the portal until somebody says so.
- **Web**: the files and pages the portal needs are declared in `internal/api/portal_paths.go`,
  independent of the build tag: `/`, `/portal`, `/portal/`, `/oidc/callback`, `/assets/`,
  `/theme/`, `/ui-config.json`, `/favicon.svg`. The console's client routes are not there,
  so the shell is not their fallback on this listener.
- **Everything else is 404**, never 405 and never a redirect: a path that is not canonical is
  off the list.
- **OIDC only**: the authorizer of this listener has no token store. An API token, even an
  administrator's, is 401.
- **The list is exported** (`trica desk paths --json`) for what stands in front to route
  exactly it: the proxy and the port are two barriers.
- **The chart** adds a container port, a Service port and a NetworkPolicy rule. It adds no
  Ingress: which proxy publishes the portal is the deployment's.

## Consequences

- A route added under `/api/v1/desk/` is marked `Portal` or is under `/desk/admin/`.
- What a portal route depends on is given to the portal's own API server
  (`internal/wiring/portal.go`), which is built with that and nothing more.
- A new public file of the web UI must be declared, or the portal does not serve it.
- The listener is in the same process: it narrows what a request can reach, not what a
  compromised process holds. The portal role (ADR 0080) runs it in a process without the
  secrets of collection.
- Rate limiting and refusal auditing are those of the main listener; behind a proxy, callers
  who do not authenticate share the proxy's address.

## Alternatives

- **Routing by host name in one mux**: rejected, see the context.
- **A second Ingress in the product's chart**: it cannot express the 404 for everything else
  portably, and the product does not know the proxy.
- **A separate binary or Deployment now**: two things to run before there is a desk to serve.
  The Deployment was added after, as an option (ADR 0080); not the binary.
