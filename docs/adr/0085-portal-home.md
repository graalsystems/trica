# ADR-0085: The home of the portal: categories, keywords and a client-side search

- **Status**: accepted (2026-12)
- **Concerns**: `internal/desk`, `internal/deskapi`, `internal/mcp`, `web/src/desk`

## Context

The home of the portal was a flat list in file order. With nine types people could not tell which
form was theirs (SUPPORT-1).

## Decision

- **Definitions** gain, all optional, `categories[]` (`key`, `title`, `description`, `icon`),
  `types[].category`, `types[].keywords` (by language) and `types[].general`. They ship in
  **0.2.3**, added to `served`. 0.3.0 is not served: it would open `file` and its siblings, which
  are not implemented. A test loads a file with the new keys and another proves `file` is refused.
- **Closed icon list.** The names are in `desk.CategoryIcons` and in `CATEGORY_ICON_NAMES`
  (`web/src/desk/categoryIcons.tsx`); a Go test reads the second and fails when they differ. The UI
  draws inline SVG for each; an unknown name gets a neutral drawing; nothing is fetched and no
  definition text is injected as markup.
- **General type.** `general: true` on at most one type. The portal links it when a search
  finds nothing and it is in the caller's visible list, so the API exposes `general` per type.
- **Search is client-side**, over the list the server already filtered. No new endpoint, so the
  ADR 0079 list is untouched, and who may see a type is unchanged.
- **API.** `GET /desk/types` adds `category`, `keywords`, `general` per type and a top-level
  `categories` (the full declared list, titles only). The MCP `desk_list_request_types` adds
  `category`; its golden file changed, which the release notes must say.
- **Lock.** `categories` is digested as one ordered entry, so a reorder changes the lock.
- **Rollback.** Revert; definitions using the new keys are then refused as unknown (ADR 0076), so
  installations must not use them before the release is out.

## Limit of the "open requests" list

The home reads the caller's latest 50 tickets (`scope=mine`) and keeps the open ones on the client, because the list API has no state filter. A person with more than 50 more recent closed tickets can see fewer open requests than they have; "see all" leads to the complete list.
