# FakeGLPI

`fake.go` is an in-process double of the **legacy REST API** of GLPI, over TLS. It is **synthesised**:
written from a description of the API's behaviour in our own words. Nothing was recorded from an
instance, the client has never talked to one, and no code or documentation text of GLPI (GPL-3.0) is
copied here.

## What it serves

| Request | Answer |
|---|---|
| `GET initSession` (`App-Token`, `Authorization: user_token …`) | `{"session_token": …}` |
| `POST Ticket` `{"input": {name, content, itilcategories_id, entities_id}}` | 201 `{"id": …}` |
| `GET search/Ticket?criteria[0][field]=1&criteria[0][searchtype]=contains&…&range=a-b` | `totalcount` and `data` keyed by field number (1 title, 2 number); 200, or 206 with `Content-Range` when partial |
| `GET Ticket/{id}` | the ticket |
| `GET killSession` | 200 |

A refusal is `["ERROR_CODE", "message"]`; the message carries a marker the client must never repeat.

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

## To check on a real instance before turning the adapter on

- Its major version, and the URL of the legacy API (`…/apirest.php`, or the versioned path of major 11).
- The API is enabled, and the API client accepts the address the requests leave from.
- The search field numbers 1 and 2 on tickets, and the status numbers in use (10 from major 11).
- The account's profile: it can create a ticket in the configured entity and category, and the search
  of its session sees that ticket. **If it does not, the guarantee against duplicates does not hold.**
- How the instance stores a title that holds `[…]`, and that a technician editing it keeps the tag.
- A ticket moved to the bin is no longer found: sending again creates a new one.
- Upload and rate limits.
