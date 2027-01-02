# ADR-0084: The GLPI double ships in the binary

- **Status**: accepted (2027-01)
- **Concerns**: `internal/desk/provider/glpi`, `cmd/trica`

## Context

The `glpi` hand-off adapter talks to a provider's instance, which an installation may not have
yet, may not be allowed to test against, or must not fill with test tickets. Its client is tested
against `FakeGLPI`, an in-process double (ADR 0005's rule of fakes). An installation that tries
the whole path (filing, approval, hand-off, follow-up) on a test environment needs the same
double reachable over its network, with a way to play the provider's technician.

A separate repository and image would keep a second description of the same API in step with the
first by hand, and drift from what the tests prove.

## Decision

- **One double, two ways to serve it.** `Mock` (`mock.go`) is the `http.Handler`; `FakeGLPI`
  serves it in process to the tests, `trica glpi-mock serve` to a network. What the tests of the
  client prove is what the served double does. A story that teaches the client a new request
  teaches the mock in the same PR.
- **In the product binary, as a command.** No new image, no new release: the image an
  installation already runs starts it with other arguments. It is not a component of `server`
  and no configuration key turns it on.
- **TLS with a certificate derived from a seed.** The client refuses plain HTTP. The mock derives
  an Ed25519 key and a self-signed certificate from a seed and its names, so the certificate is
  the same at every start: it is published (`trica glpi-mock cert`) and trusted before the mock
  runs, with no certificate manager. A seed of its own is passed by reference; without one, a
  public seed serves a try on one machine.
- **An admin plane, off unless a token is given.** It plays the technician (status, follow-ups)
  and injects the faults the tests use. A wrong token gets 404, as no admin plane.
- **Memory only, bounded.** Documents are capped per file and in all, the request log keeps the
  latest 1000 and no token. A restart empties it.

## Consequences

- The double is part of what is shipped and tested: its code counts in the coverage and the lint.
- It is synthesised, like `FakeGLPI`. Passing against it proves the client matches our reading
  of the API, not that a given instance behaves so: `testdata/README.md` lists what to check on
  a real one.
- Whoever reaches the mock trusts a certificate whose key is derived from the seed: the seed is
  handled as a secret wherever the mock is reached over a network.
