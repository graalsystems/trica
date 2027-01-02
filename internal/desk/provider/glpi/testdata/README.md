# FakeGLPI and the GLPI mock

`mock.go` is a double of the **legacy REST API** of GLPI, as an `http.Handler` (`Mock`). It is
**synthesised**: written from a description of the API's behaviour in our own words. Nothing was
recorded from an instance, the client has never talked to one, and no code or documentation text
of GLPI (GPL-3.0) is copied here.

It is served two ways:

- `FakeGLPI` (`fake.go`): in process, over TLS, for the tests of this package;
- `trica glpi-mock serve` (`mock_tls.go`, `cmd/trica/glpimock.go`): a process an installation
  reaches over the network to try its hand-offs without a provider
  ([reference](../../../../../docs/reference/glpi-mock.md)). It adds an admin plane, where a test
  or a person plays the provider's technician.

Everything is held in memory: tickets, follow-ups, documents (10 MiB a file, 200 MiB in all),
the latest 1000 requests (without a token).

## What it serves

| Request | Answer |
|---|---|
| `GET initSession` (`App-Token`, `Authorization: user_token …`) | `{"session_token": …}` |
| `POST Ticket` `{"input": {name, content, itilcategories_id, entities_id}}` | 201 `{"id": …}` |
| `GET search/Ticket?criteria[i][…]&range=a-b` | criteria joined by AND: field 1 (title) `contains`, 2 (number) `equals`, 12 (status) `equals`, 19 (last modification) `morethan` / `lessthan` (`YYYY-MM-DD hh:mm:ss`, UTC); `sort` 2 or 19 and `order`; `forcedisplay[i]`; `totalcount` and `data` keyed by field number; 200, or 206 with `Content-Range` when partial. Without `sort`, newest first. Anything else: 400 |
| `GET Ticket/{id}` | the ticket, with `date` and `date_mod` |
| `GET Ticket/{id}/ITILFollowup` | its follow-ups: `content`, `is_private`, `users_id` (2 for what the API account wrote, 7 for the technician), `date` |
| `POST ITILFollowup` `{"input": {itemtype: "Ticket", items_id, content, is_private}}` | 201 `{"id": …}` |
| `POST Document`, multipart: `uploadManifest` `{"input": {name, _filename: [f], itemtype: "Ticket", items_id}}` and the file in `filename[0]` | 201 `{"id": …}`; the document is linked to the ticket |
| `GET Ticket/{id}/Document_Item` | the links of its documents |
| `GET killSession` | 200 |

A refusal is `["ERROR_CODE", "message"]`; the message carries a marker the client must never repeat.
A follow-up, a document or a status change moves the ticket's last modification date.

## Cases

| Case | Knob | What the client does |
|---|---|---|
| Expired session | `ExpireSessions()` | opens a new one and sends the request again, once |
| 401 that stays | `Status(op, 401, -1)` | `ErrUnauthorized` after one retry |
| Refused application token or unknown ticket | — | `ErrRejected` / `ErrNotFound` |
| 500 | `Status(op, 500, n)` | `ErrServer`, no retry |
| Unreadable answer (a proxy's HTML page) | `Body(op, …)` | `ErrUnreadable`; never taken for "no such ticket" |
| Slow answer | `Delay(op, d)` | `ErrUnreachable` at the timeout |
| Answer lost after a creation | `LoseCreateAnswers(n)` | `ErrUnreachable`; the next call finds the ticket by its reference: no duplicate |
| Unknown status | `SetStatus(id, …)` | `StateUnknown`, not an error |
| Paged search | `PageLimit(n)` | follows every page; keeps the lowest number |
| The provider moves or answers a ticket | `SetStatus(id, …)`, `AddFollowup(id, …)` | reads the state; lists the follow-ups modified since its last pass |

On the admin plane of `trica glpi-mock`, the same knobs are `POST /__admin/faults` and
`POST /__admin/tickets/{id}/status|followups`.

## To check on a real instance before turning the adapter on

- Its major version, and the URL of the legacy API (`…/apirest.php`, or the versioned path of major 11).
- The API is enabled, and the API client accepts the address the requests leave from.
- The search field numbers 1 and 2 on tickets, and the status numbers in use (10 from major 11).
- The account's profile: it can create a ticket in the configured entity and category, and the search
  of its session sees that ticket. **If it does not, the guarantee against duplicates does not hold.**
- How the instance stores a title that holds `[…]`, and that a technician editing it keeps the tag.
- A ticket moved to the bin is no longer found: sending again creates a new one.
- Upload and rate limits.
- The search field numbers 12 (status) and 19 (last modification), the `morethan` search type on a
  date, and the time zone the instance writes its dates in (the mock writes UTC).
- The shape of a follow-up (`users_id`, `is_private`) and of a document upload (`uploadManifest`,
  `filename[0]`), and whether the account's profile may add a follow-up or a document to its ticket.
