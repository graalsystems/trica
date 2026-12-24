import { screen } from "@testing-library/react";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp } from "../test/support";

// The titles and group names of the definitions, in the reader's language, and what is
// shown when the API gives none.

const words = { title: "Non-standard software", title_text: { en: "Non-standard software", fr: "Logiciel hors liste" } };
const direction = { group: "technical-direction", group_label: { en: "Technical direction", fr: "Direction technique" } };
const TICKET = {
  id: "t1", key: "REQ-000001", kind: "request", type: "software", ...words, state: "open", version: 1,
  created_at: "2026-12-01T09:00:00Z", updated_at: "2026-12-01T09:00:00Z", requester_email: "sam@example.test", filed_via: "portal",
  answers: [], comments: [], duplicates: [], allowed: [], blocked: [], tasks: [],
  approvals: [
    { id: "l1", stage: 1, ...direction, holder: "technical-direction", holder_label: direction.group_label, state: "requested", blocked: false, may_decide: false },
    // A group the definitions no longer name.
    { id: "l2", stage: 2, group: "former-board", state: "pending", blocked: true, may_decide: false },
  ],
};
const TASK = { id: "k1", key: "order", label: { en: "Order it", fr: "Le commander" }, kind: "internal", ...direction, state: "open", allowed: [] };

const show = (at: string) => {
  mockApi({
    ...defaultRoutes({ ...meWith(["desk.use"]), desk: { groups: ["technical-direction"] } }),
    "GET /desk/tickets/REQ-000001": TICKET,
    "GET /desk/tickets": { items: [TICKET], total: 1, limit: 50, offset: 0 },
    "GET /desk/approvals": { items: [{ ticket: TICKET, approval: TICKET.approvals[0], duplicates: [] }] },
    "GET /desk/tasks": { items: [{ ticket: TICKET, task: TASK }] },
  });
  renderApp({ at, locale: "fr" });
};

describe("the desk in the reader's language", () => {
  it("names the ticket and who decides, and keeps the key of a group without a name", async () => {
    show("/portal/tickets/REQ-000001");
    expect(await screen.findByRole("heading", { level: 1, name: "Logiciel hors liste" })).toBeInTheDocument();
    expect(screen.getByText("Direction technique")).toBeInTheDocument();
    expect(screen.getByText("former-board")).toBeInTheDocument();
    expect(screen.queryByText("technical-direction")).not.toBeInTheDocument();
  });

  it.each([
    ["/portal/tickets", /^Logiciel hors liste$/, null],
    ["/portal/approvals", /^Logiciel hors liste$/, "Direction technique"],
    ["/portal/work", /Le commander — Logiciel hors liste/, "Direction technique"],
  ])("does so in the list at %s", async (at, link, group) => {
    show(at);
    expect(await screen.findByRole("link", { name: link })).toBeInTheDocument();
    if (group) expect(screen.getByText(group)).toBeInTheDocument();
  });
});
