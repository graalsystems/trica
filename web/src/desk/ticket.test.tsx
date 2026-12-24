import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, problem, renderApp, type Handler } from "../test/support";

const l = (en: string) => ({ en, fr: `${en} (fr)` });

const TICKET = {
  id: "0b000000-0000-4000-8000-000000000001", key: "REQ-000001", kind: "request", type: "standard-hardware", title: "Laptop",
  state: "awaiting_approval", version: 1, amount_cents: 140000, currency: "EUR",
  created_at: "2026-12-01T09:00:00Z", updated_at: "2026-12-02T10:00:00Z",
  requester_email: "sam@example.test", requester_name: "Sam", filed_via: "portal",
  answers: [
    { field: "item", kind: "choice", label: l("Model"), value: "laptop", choices: [{ key: "laptop", label: l("Laptop") }] },
    { field: "urgent", kind: "boolean", label: l("Urgent"), value: true, choices: [] },
    { field: "seats", kind: "number", label: l("Seats"), value: 2, choices: [] },
    { field: "estimate", kind: "amount", label: l("Estimate"), value: 1250, currency: "EUR", choices: [] },
    { field: "note", kind: "text", label: l("Note"), value: "as said", choices: [] },
  ],
  approvals: [{ id: "line-1", stage: 1, group: "purchasing", holder: "purchasing", state: "requested", blocked: false, may_decide: false }],
  tasks: [], comments: [], duplicates: [], allowed: ["comment"], blocked: [],
};
const APPROVER_VIEW = {
  ...TICKET,
  approvals: [{ ...TICKET.approvals[0], may_decide: true }],
  duplicates: [{ key: "REQ-000000", state: "open", created_at: "2026-11-01T09:00:00Z" }],
  allowed: ["comment", "decide"],
};

function server(ticket: object = TICKET, more: Record<string, Handler> = {}) {
  return mockApi({ ...defaultRoutes(meWith(["desk.use"])), "GET /desk/tickets/REQ-000001": ticket, ...more });
}

const open = async () => {
  renderApp({ at: "/portal/tickets/REQ-000001" });
  await screen.findByRole("heading", { level: 1, name: "Laptop" });
  return userEvent.setup();
};

describe("the ticket page", () => {
  it("shows the answers in words and the approval steps, with only the actions the server allows", async () => {
    server();
    await open();
    const request = screen.getByRole("region", { name: "The request" });
    for (const said of ["Laptop", "yes", "2", "€12.50", "as said"]) expect(within(request).getByText(said)).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Approvals" })).toHaveTextContent("Waiting");
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Withdraw the request" })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /Internal note/ })).not.toBeInTheDocument();
    await expectNoA11yViolations();
  });

  it("blocks a rejection without a reason, then posts the decision and shows the new state", async () => {
    const api = server(APPROVER_VIEW, {
      "POST /desk/tickets/REQ-000001/approvals/line-1/decision": {
        ...APPROVER_VIEW, state: "rejected", allowed: ["comment"],
        approvals: [{ ...TICKET.approvals[0], state: "rejected", comment: "no budget", decided_by_name: "Bo", decided_at: "2026-12-03T10:00:00Z" }],
      },
    });
    const user = await open();
    expect(screen.getByRole("note")).toHaveTextContent("REQ-000000");
    await expectNoA11yViolations();
    await user.click(screen.getByRole("button", { name: "Reject" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Say why you reject it.");
    expect(screen.getByRole("textbox", { name: /Reason/ })).toHaveFocus();
    expect(api.count("POST /desk/tickets/REQ-000001/approvals/line-1/decision")).toBe(0);
    await user.type(screen.getByRole("textbox", { name: /Reason/ }), "no budget");
    await user.click(screen.getByRole("button", { name: "Reject" }));
    expect(await screen.findByText("no budget")).toBeInTheDocument();
    expect(api.calls.find((c) => c.path.endsWith("/decision"))?.body).toEqual({ verdict: "reject", reason: "no budget" });
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  it("approves without a reason, and reads the ticket again when somebody was faster", async () => {
    const api = server(APPROVER_VIEW, {
      "POST /desk/tickets/REQ-000001/approvals/line-1/decision": problem(409, "already-decided", "the line is already decided or cancelled"),
    });
    const user = await open();
    await user.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("already decided");
    await waitFor(() => expect(api.count("GET /desk/tickets/REQ-000001")).toBe(2));
    expect(api.calls.find((c) => c.path.endsWith("/decision"))?.body).toEqual({ verdict: "approve" });
  });

  it("says why a session that is no person's cannot decide", async () => {
    server({ ...TICKET, blocked: [{ action: "decide", reason: "human-only" }] });
    await open();
    expect(screen.getByText(/the act of a person who has signed in/)).toBeInTheDocument();
  });

  it("posts a comment, internal where allowed", async () => {
    const api = server({ ...TICKET, allowed: ["comment", "comment_internal"] }, { "POST /desk/tickets/REQ-000001/comments": { status: 201, body: {} } });
    const user = await open();
    await user.type(screen.getByRole("textbox", { name: "Add a comment" }), "ordered");
    await user.click(screen.getByRole("checkbox", { name: /Internal note/ }));
    await user.click(screen.getByRole("button", { name: "Post" }));
    await waitFor(() => expect(api.count("GET /desk/tickets/REQ-000001")).toBe(2));
    expect(api.calls.find((c) => c.path.endsWith("/comments"))?.body).toMatchObject({ body: "ordered", visibility: "internal" });
  });

  it("asks twice before withdrawing", async () => {
    const api = server({ ...TICKET, allowed: ["cancel"] }, { "POST /desk/tickets/REQ-000001/cancel": { ...TICKET, state: "cancelled", allowed: [] } });
    const user = await open();
    await user.click(screen.getByRole("button", { name: "Withdraw the request" }));
    expect(api.count("POST /desk/tickets/REQ-000001/cancel")).toBe(0);
    await user.click(screen.getByRole("button", { name: "Yes, withdraw" }));
    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
  });
});

describe("the approvals inbox", () => {
  it("lists what waits for the caller, each opening its ticket", async () => {
    server(APPROVER_VIEW, {
      "GET /desk/approvals": { items: [{ ticket: TICKET, approval: APPROVER_VIEW.approvals[0], duplicates: [] }] },
    });
    renderApp({ at: "/portal/approvals" });
    const link = await screen.findByRole("link", { name: "Laptop" });
    await expectNoA11yViolations();
    await userEvent.setup().click(link);
    expect(await screen.findByRole("button", { name: "Approve" })).toBeInTheDocument();
  });

  it("says when nothing waits", async () => {
    server(TICKET, { "GET /desk/approvals": { items: [] } });
    renderApp({ at: "/portal/approvals" });
    expect(await screen.findByText("Nothing waits for your decision.")).toBeInTheDocument();
  });
});
