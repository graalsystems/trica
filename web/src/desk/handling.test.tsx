import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, problem, renderApp, type Handler } from "../test/support";

const l = (en: string) => ({ en, fr: `${en} (fr)` });

const TASK = { id: "k1", key: "order", label: l("Order the laptop"), kind: "external", group: "office-admin", provider: "Supplier", state: "open", allowed: ["complete", "send"] };
const TICKET = {
  id: "t1", key: "REQ-000001", kind: "request", type: "standard-hardware", title: "Laptop", state: "open", version: 2,
  created_at: "2026-12-01T09:00:00Z", requester_email: "sam@example.test", filed_via: "portal",
  answers: [], approvals: [], tasks: [TASK], comments: [], duplicates: [], allowed: [], blocked: [],
};
const HANDOFF = {
  provider: "Supplier", automatic: false, new_ticket_url: "https://supplier.example/new", reference: "REQ-000001",
  title: "[REQ-000001] Laptop", body: "One laptop, please.", digest: "d1",
};
const SENT = { ...TICKET, version: 3, tasks: [{ ...TASK, state: "waiting_external", handoff_text: "One laptop, please.", allowed: ["complete", "set_reference"] }] };

function server(ticket: object = TICKET, more: Record<string, Handler> = {}) {
  return mockApi({
    ...defaultRoutes({ ...meWith(["desk.use"]), desk: { groups: ["office-admin"] } }),
    "GET /desk/tickets/REQ-000001": ticket,
    "GET /desk/tickets/REQ-000001/tasks/k1/handoff": HANDOFF,
    ...more,
  });
}

const open = async () => {
  renderApp({ at: "/portal/tickets/REQ-000001" });
  await screen.findByRole("heading", { level: 1, name: "Laptop" });
  return userEvent.setup();
};

describe("handling a ticket", () => {
  it("shows the exact text before the click and sends the digest of that text", async () => {
    const api = server(TICKET, { "POST /desk/tickets/REQ-000001/tasks/k1/send": SENT });
    const user = await open();
    expect(await screen.findByText(/One laptop, please\./)).toHaveTextContent("[REQ-000001] Laptop");
    expect(screen.getByRole("link", { name: "Open at the provider" })).toHaveAttribute("href", "https://supplier.example/new");
    await expectNoA11yViolations();
    await user.type(screen.getByRole("textbox", { name: /if you have it/ }), " S-9 ");
    await user.click(screen.getByRole("button", { name: "I have sent it" }));
    expect(await screen.findByText("With the provider")).toBeInTheDocument();
    expect(api.calls.find((c) => c.path.endsWith("/send"))?.body).toEqual({ digest: "d1", reference: "S-9" });
    expect(screen.queryByRole("button", { name: "I have sent it" })).not.toBeInTheDocument();
  });

  it("reads the text again when it changed since it was shown", async () => {
    const api = server(TICKET, { "POST /desk/tickets/REQ-000001/tasks/k1/send": problem(409, "handoff-changed", "the text has changed") });
    const user = await open();
    await user.click(await screen.findByRole("button", { name: "I have sent it" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("the text has changed");
    await waitFor(() => expect(api.count("GET /desk/tickets/REQ-000001/tasks/k1/handoff")).toBe(2));
  });

  it("records the reference, then marks the task done", async () => {
    const api = server(SENT, {
      "PUT /desk/tickets/REQ-000001/tasks/k1/reference": SENT,
      "POST /desk/tickets/REQ-000001/tasks/k1/complete": { ...SENT, state: "resolved", tasks: [{ ...TASK, state: "done", result_note: "delivered", allowed: [] }], allowed: ["reopen"] },
    });
    const user = await open();
    await user.type(screen.getByRole("textbox", { name: /reference for/ }), "S-9");
    await user.click(screen.getByRole("button", { name: "Save the reference" }));
    await waitFor(() => expect(api.calls.find((c) => c.method === "PUT")?.body).toEqual({ reference: "S-9" }));
    await user.type(screen.getByRole("textbox", { name: /What was done/ }), "delivered");
    await user.click(screen.getByRole("button", { name: "Mark “Order the laptop” as done" }));
    expect(await screen.findByText("delivered")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reopen the request" })).toBeInTheDocument();
  });

  it("offers nothing on a task the server allows nothing on", async () => {
    server({ ...TICKET, tasks: [{ ...TASK, allowed: [] }] });
    await open();
    expect(screen.queryByRole("button", { name: /Mark/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "I have sent it" })).not.toBeInTheDocument();
  });

  it("lists the work of the caller's groups, to do before waiting", async () => {
    server(TICKET, {
      "GET /desk/tasks": { items: [{ ticket: TICKET, task: TASK }, { ticket: TICKET, task: { ...TASK, id: "k2", label: l("Ship it"), state: "waiting_external" } }] },
    });
    renderApp({ at: "/portal/work" });
    expect(await screen.findByRole("link", { name: /Order the laptop/ })).toHaveAttribute("href", "/portal/tickets/REQ-000001");
    expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["To do", "Waiting"]);
    expect(screen.getByRole("link", { name: "Work" })).toBeInTheDocument();
    await expectNoA11yViolations();
  });
});
