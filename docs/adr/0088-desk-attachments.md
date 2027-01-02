# ADR-0088: Desk attachments

- **Status**: accepted (2027-01)
- **Concerns**: `internal/desk`, `internal/deskapi`, `internal/api`, `internal/mcp`, `internal/store/migrations`, `web/src/desk`

## Context

Some requests need a document. Without attachments people mail them beside the ticket and an
approver decides without seeing them (SUPPORT-7). The definition format reserves the `file` field
kind and `min_files`, `max_files`, `min_files_if` for 0.3.0. This is the one place where bytes written
by a requester are stored and then served to other people, so the rules below are security rules.

## Decision

- **Storage** (ADR 0074): one table `desk_attachments` beside the desk tables, never claims. The
  bytes are a `bytea`. A row is *pending* (no ticket) until it is referenced, then attached. Nothing
  is deleted, except the purge of pending rows, which are not inventory. A trigger keeps attached
  rows from being changed or deleted.
- **Limits.** 10 MiB per file and 25 MiB per ticket are constants. The daily quota is
  `desk.attachments.daily_quota_bytes` (default 50 MiB per person, rolling 24 h, counted on every
  upload by `created_at`, pending or attached); a non-positive value is refused.
- **Type** is decided by sniffing the content (`http.DetectContentType`, plus a plain-text check:
  valid UTF-8, no NUL or control byte but `\n \r \t`) against PDF, PNG, JPEG and plain text. Never by the
  name or the client header. The stored type is the sniffed one.
- **Statuses.** Over 10 MiB: 413. Type outside the list: 415. Ticket over 25 MiB: 422. Daily
  quota: 429, slug `attachment-quota`, with `Retry-After`. Wrong counts at filing: 422 with a field.
  A ticket that is closed, resolved, rejected or cancelled takes no attachment: 409.
- **Upload first.** `POST /api/v1/desk/attachments` (raw body, explicit `MaxBody` of 10 MiB plus
  slack, name in a query parameter) creates a pending upload owned by the caller, who must be a
  person. Only the owner references it, once: at filing (the answer of a `file` field is a list of
  upload ids) or on a ticket (`POST .../tickets/{id}/attachments`, by whoever may comment).
  A foreign, used or missing id is refused the same way. The ownership check runs after the
  idempotency lookup, so a retry with the same key and ids returns the same ticket; the same key with
  other ids is a different request and gets the existing 409.
- **Concurrency.** Referencing runs in the desk write transaction, locks the ticket row, sums
  attached plus pending bytes, attaches, and bumps `desk_tickets.version`. A refusal leaves the upload
  pending. Upload takes a per-person advisory lock around the quota sum and the insert.
- **Download** is `Content-Disposition: attachment` (name sanitised, RFC 6266 encoded),
  `X-Content-Type-Options: nosniff` and the stored type; never inline, no preview. Visibility is the
  ticket's `visibleTo`; an invisible or unknown ticket or attachment is the same 404. The content
  security policy is unchanged: a plain link, no `blob:`.
- **The name is data**: at most 255 characters, no control characters, path parts dropped, shown as
  text. No attachment text (name or bytes) is in an audit event, a log, a mail or a webhook: ids,
  sizes and digests only.
- **Digest of a decision.** `ticket.FormDigest` stays the form-only digest fixed at filing. The
  `file` answers are not in the form. `AttachmentsDigest` is the SHA-256 over the sorted list of
  `(field key, attachment sha256)`. `DecisionDigest` is the form digest when the ticket has no
  attachment, so existing approvals stay valid, else `sha256(form digest ‖ attachments digest)`. It is
  computed inside the decision transaction from the attached rows, and is the only value written to
  `desk_approvals.form_digest`: by `decide` and by `rejectLate`, and by any future writer. The ticket
  exposes it as `approval_digest`; a decide request may carry the `digest` the approver read and is refused
  with 409 when it no longer matches, nothing recorded.
- **Added after approval** is computed, not stored: an attachment referenced after the earliest
  `decided_at` of a decision by a person (not the desk system). One referenced at filing never is.
- **Definitions.** `file`, `min_files`, `max_files` (absent or 0 means 1) and `min_files_if` (closed
  conditions) are served from 0.3.0, which joins `served`. `retention` is also a 0.3.0 key and stays
  refused until its own story: it moves to `later`. The validator refuses `min_files` above `max_files`,
  a negative count, and the keys on a field that is not a file.
- **Purge.** One more step of `Engine.Tick` deletes pending uploads older than 24 h and logs
  `attachment.purged` with a count and the ids. Its failure never stops the other timers.
- **MCP** reports the number of attachments and their names as untrusted text, never bytes, never a
  hash, and offers no upload.

- **Cut.** This story delivers the server only. The portal (file field, list, "added after approval"
  mark, translations, browser tests) is a follow-up ticket; its download will use the existing
  `web/src/export/download.ts` helper, so no cookie and no short-lived link is needed.

## Consequences

- The database grows with the attachments: bounded by 25 MiB per ticket and the daily quota.
- Rolling the schema back loses the attachments; approvals keep their stored digest, which can no
  longer be recomputed for a ticket that had attachments. Definitions using `file` must be removed
  before deploying a build that refuses them.
- No antivirus, no preview, no retention, no deletion by the requester, no sending to a provider.
