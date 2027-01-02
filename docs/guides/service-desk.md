# Using the service desk

The portal of the service desk is at `/portal`. It needs a single sign-on session: a pasted token
opens nothing there. An account with no right on the desk is told so.

## Asking for something

1. **New request** lists the types you may file, under categories. Press `/` to search by title,
   description, category or keyword; your open requests, approvals and tasks waiting are shown
   above the list. Open one and answer its questions. Where the type
   allows it, you can file for a colleague, including one who has not arrived yet.
   A question of the kind **file** takes documents, but the portal has no file field yet: attachments are
   served by the API (`docs/reference/api.md`) and the portal is a follow-up ticket. Only PDF, PNG, JPEG and
   plain text are accepted, 10 MiB at most each and 25 MiB for a request. An upload not used within 24 hours
   is purged.
2. **Check who will approve** shows the amount and the approval steps before anything is sent.
3. **Send the request.** It opens on its own page, which follows it from then on: approvals, work,
   comments. While it waits for approval you can withdraw it. Through the API, a file can be added to it later; it is listed
   with its size, who added it and when, and only downloads (it is never served inline).

**My requests** lists what you filed.

## Approving

**Approvals** lists what waits for your decision. Open the request and approve it, or reject it with
a reason. Only a person who has signed in can decide, and never on their own request. The files of the
request are listed by the API (the portal page will show them in the follow-up): a decision covers exactly what was read, and if a file is added
meanwhile the decision is refused and the request is read again. The API marks a file added after the first
approval `added_after_approval`.

## Handling

**Work** appears to members of a group of the desk's definitions. It lists the unfinished tasks of
your groups, to do before waiting.

For a task that a provider performs, the request's page shows the exact text the provider gets,
before anything is clicked. Where the desk delivers it, **Send to the provider** sends that text
once. Otherwise copy it, paste it at the provider's, then press **I have sent it**. Record the
reference the provider gives, and mark the task done when the work is. A request whose last task is
done is resolved; it can be reopened for seven days.

The definitions that decide who sees and does what are described in the
[desk definitions reference](../reference/desk-definitions.md).
