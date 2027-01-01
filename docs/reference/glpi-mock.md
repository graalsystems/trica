# `trica glpi-mock`

A test double of the legacy REST API of GLPI, for an installation that tries its hand-offs to a
provider ([desk definitions](desk-definitions.md), adapter `glpi`) before it has one, or without
touching it. It is the `Mock` of `internal/desk/provider/glpi`, the one the tests of the client run
against ([what it serves](../../internal/desk/provider/glpi/testdata/README.md)), served over TLS
with an admin plane ([ADR 0084](../adr/0084-glpi-mock-in-the-binary.md)).

**Everything is in memory and lost at restart.** It is a double: never give it real data, and
never leave it where people file real requests.

## serve

```
trica glpi-mock serve [--addr :8443] [--tls-name NAME]... [--tls-seed REF]
                      [--app-token REF] [--user-token REF] [--admin-token REF]
```

| Flag | Meaning |
|---|---|
| `--addr` | address to listen on (TLS) |
| `--tls-name` | a DNS name or an address the certificate is for; repeatable; default `localhost` and `127.0.0.1` |
| `--tls-seed` | reference (`file:` or `env:`) of the seed the key and the certificate are derived from. Empty: a public seed, for a try on one machine only |
| `--app-token`, `--user-token` | references of the tokens the API accepts; empty: the fixed tokens of the tests (`fake-app-token-0000~not-real`, `fake-user-token-0000~not-real`) |
| `--admin-token` | reference of the token of the admin plane, given in `X-Mock-Admin-Token`; empty: no admin plane (404) |

It logs one JSON line at start (address, names of the certificate, whether the admin plane is
on), never a token. `SIGTERM` stops it. `/healthz` answers `ok` without a token, for probes.

## cert

```
trica glpi-mock cert [--tls-name NAME]... [--tls-seed REF]
```

Prints the PEM certificate `serve` presents with the same names and seed. The certificate is
Ed25519 and derived from the seed: the same seed and names give the same certificate, byte for
byte, at every start. The client can therefore trust it before the mock runs: put the PEM in the
roots of whatever reaches the mock. It is its own authority and valid from 2026 to 2036.

## The admin plane

With `--admin-token`, under `/__admin/`, header `X-Mock-Admin-Token`. A wrong or missing token
gets 404, like a mock without an admin plane.

| Request | Effect |
|---|---|
| `GET /__admin/tickets` | the tickets, their follow-ups (`by_api`: written by the API account) and documents (name, type, size, SHA-256; no content) |
| `GET /__admin/tickets/{id}/documents/{n}` | the content of a document |
| `POST /__admin/tickets/{id}/status` `{"status": 5}` | the provider's technician moves the ticket (1 new, 2 and 3 in progress, 4 waiting, 5 solved, 6 closed, 10 approval) |
| `POST /__admin/tickets/{id}/followups` `{"content": "…", "private": false}` | the technician answers |
| `POST /__admin/faults` | `{"op": "create", "status": 503, "count": 2}` (`count` -1: until cleared); `{"op": "get", "delay_ms": 3000}`; `{"op": "get", "body": "<html>…"}`; `{"op": "get", "clear": true}`; `{"lose": 1}` (the next creation succeeds and its answer is lost); `{"page_limit": 2}`; `{"expire_sessions": true}` |
| `GET /__admin/requests` | the latest 1000 requests the API received, without a token |
| `POST /__admin/reset` | back to empty |

Operations named in faults: `initSession`, `killSession`, `search`, `create`, `get`,
`followups`, `addFollowup`, `addDocument`, `documents`.

## Example

```sh
trica glpi-mock cert --tls-name localhost > /tmp/glpi-mock.pem
echo -n admin > /tmp/admin-token
trica glpi-mock serve --addr 127.0.0.1:8443 --admin-token file:/tmp/admin-token &
curl --cacert /tmp/glpi-mock.pem https://localhost:8443/healthz
curl --cacert /tmp/glpi-mock.pem -H 'X-Mock-Admin-Token: admin' \
  -d '{"status": 5}' https://localhost:8443/__admin/tickets/1/status
```
