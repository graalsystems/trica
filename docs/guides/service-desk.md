# Using the service desk

The portal of the service desk is at `/portal`. It needs a single sign-on session: a pasted token
opens nothing there. An account with no right on the desk is told so.

## Asking for something

1. **New request** lists the types you may file, under categories. Press `/` to search by title,
   description, category or keyword; your open requests, approvals and tasks waiting are shown
   above the list. Open one and answer its questions. Where the type
   allows it, you can file for a colleague, including one who has not arrived yet.
2. **Check who will approve** shows the amount and the approval steps before anything is sent.
3. **Send the request.** It opens on its own page, which follows it from then on: approvals, work,
   comments. While it waits for approval you can withdraw it.

**My requests** lists what you filed.

## Approving

**Approvals** lists what waits for your decision. Open the request and approve it, or reject it with
a reason. Only a person who has signed in can decide, and never on their own request.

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

## The inventory at the portal's address

With `http.portal_inventory` (ADR 0087), the people who handle tickets read the inventory from
the same address, from anywhere, and reach an object from a ticket and its tickets from the
object (`GET /desk/tickets?object=<id>`). What is exposed: the read-only paths listed in the
[security reference](../reference/security.md#the-inventory-on-the-portal-listener), nothing
that writes. What protects it, on every request: the sign-in through your identity provider,
the `read` role held globally (a read limited to some types or sites is not enough on this
listener: those people read on the private console), a second factor proved in the access
token, a token that lives at most `max_token_lifetime`, limits per person and per address, and
a journal. Proposing, approving a proposal and administering stay on the private console, and
the page says so.

To set it up:

- Give `auth.oidc.interactive_clients` (required) and `http.portal_inventory` with the claim
  your provider puts in the **access token** (`acr` or `amr`) and the values that mean a second
  factor; make the provider issue access tokens of 15 minutes or less.
- Set `http.trusted_proxies` to your proxy, or the per-address limit is shared by everybody.
- Somebody without the role sees the portal exactly as before: the desk routes answer as they
  did, and every inventory path answers the same refusal whether the object exists or not.
- To remove it, delete `http.portal_inventory`: the paths answer 404 again.
