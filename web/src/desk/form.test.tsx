import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp, type Handler } from "../test/support";
import { answers, cents } from "./form";

const l = (en: string) => ({ en, fr: `${en} (fr)` });
const field = (key: string, kind: string, more: object = {}) => ({
  key, kind, label: l(key), help: {}, required: false, choices: [], share_with_provider: false, ...more,
});
const many = Array.from({ length: 7 }, (_, i) => ({ key: `site-${i}`, label: l(`Site ${i}`) }));

const TYPE = {
  key: "standard-hardware", kind: "request", title: l("Standard hardware"), description: l("From the list"),
  may_file: true, may_file_for_others: false, revision: 1, amount_from: "item",
  fields: [
    field("item", "choice", {
      required: true, share_with_provider: true,
      choices: [{ key: "laptop", label: l("Laptop"), price_cents: 140000, currency: "EUR" }, { key: "screen", label: l("Screen") }],
    }),
    field("site", "choice", { choices: many }),
    field("extras", "multi_choice", { choices: [{ key: "dock", label: l("Dock") }, { key: "bag", label: l("Bag") }] }),
    field("note", "long_text", { help: l("Anything useful"), max_length: 200 }),
    field("old", "text"),
    field("seats", "number"),
    field("estimate", "amount", { currency: "EUR" }),
    field("needed", "date"),
    field("urgent", "boolean"),
  ],
};

const PREVIEW = {
  type: "standard-hardware", title: "Laptop", revision: 1, state: "awaiting_approval", amount_cents: 140000, currency: "EUR",
  approvals: [
    { stage: 2, group: "direction", blocked: true },
    { stage: 1, group: "purchasing-under-500", holder: "purchasing", holder_label: l("Purchasing team"), blocked: false },
  ],
};

const FILED = {
  id: "t7", key: "REQ-000007", title: "Laptop", state: "awaiting_approval", created_at: "2026-12-01T09:00:00Z",
  answers: [], approvals: [], tasks: [], comments: [], duplicates: [], allowed: [], blocked: [],
};

function server(more: Record<string, Handler> = {}, type: object = TYPE) {
  return mockApi({
    ...defaultRoutes(meWith(["desk.use"])),
    "GET /desk/types/standard-hardware": type,
    "GET /desk/tickets": { items: [], total: 0, limit: 50, offset: 0 },
    "POST /desk/tickets/preview": PREVIEW,
    "POST /desk/tickets": { status: 201, body: FILED },
    "GET /desk/tickets/REQ-000007": FILED,
    ...more,
  });
}

const open = async () => {
  renderApp({ at: "/portal/new/standard-hardware" });
  await screen.findByRole("heading", { level: 1, name: "Standard hardware" });
  return userEvent.setup();
};

describe("the request form", () => {
  it("renders every kind with its label, priced choices as cards and many as a list", async () => {
    server();
    await open();
    const item = screen.getByRole("group", { name: "item" });
    expect(within(item).getByRole("radio", { name: /Laptop.*1,400/ })).toBeInTheDocument();
    expect(item).toHaveTextContent("passed on to the provider");
    expect(screen.getByRole("combobox", { name: /site/ })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: /extras/ })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /note/ })).toHaveAccessibleDescription("Anything useful");
    expect(screen.getByRole("textbox", { name: /old/ })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /seats/ })).toHaveAttribute("inputmode", "numeric");
    expect(screen.getByRole("textbox", { name: /estimate/ })).toHaveAttribute("inputmode", "decimal");
    expect(screen.getByLabelText(/needed/)).toHaveAttribute("type", "date");
    expect(screen.getByRole("checkbox", { name: "urgent" })).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "For whom" })).not.toBeInTheDocument();
    await expectNoA11yViolations();
  });

  it("shows who will approve before anything is filed, then files once with one key", async () => {
    const api = server();
    const user = await open();
    await user.click(screen.getByRole("radio", { name: /Laptop/ }));
    await user.click(screen.getByRole("checkbox", { name: "Bag" }));
    await user.type(screen.getByRole("textbox", { name: /seats/ }), "2");
    await user.type(screen.getByRole("textbox", { name: /estimate/ }), "12,5");
    expect(screen.queryByRole("button", { name: "Send the request" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    const plan = await screen.findByRole("region", { name: "Who will approve" });
    const steps = within(plan).getAllByText(/^Step/).map((s) => s.parentElement?.textContent);
    expect(steps[0]).toContain("Purchasing team");
    expect(steps[1]).toContain("direction");
    expect(steps[1]).toContain("Nobody can decide this step today");
    expect(api.count("POST /desk/tickets")).toBe(0);
    const preview = api.calls.find((c) => c.path === "/desk/tickets/preview");
    expect(preview?.body).toEqual({ type: "standard-hardware", answers: { item: "laptop", extras: ["bag"], seats: 2, estimate: 1250 } });
    await expectNoA11yViolations();

    await user.click(screen.getByRole("button", { name: "Send the request" }));
    expect(await screen.findByText("REQ-000007 was filed.")).toBeInTheDocument();
    const filed = api.calls.find((c) => c.path === "/desk/tickets" && c.method === "POST");
    expect((filed?.body as { idempotency_key: string }).idempotency_key).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("forgets the plan when the form changes", async () => {
    server();
    const user = await open();
    await user.click(screen.getByRole("radio", { name: /Laptop/ }));
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await screen.findByRole("region", { name: "Who will approve" });
    await user.click(screen.getByRole("radio", { name: /Screen/ }));
    expect(screen.queryByRole("region", { name: "Who will approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Send the request" })).not.toBeInTheDocument();
  });

  it("puts the server's refusals on their fields and moves to the summary", async () => {
    const refusal = { status: 422, body: { type: "urn:trica:problem:invalid-form", title: "x", status: 422, errors: [{ field: "item", message: "is required" }] } };
    server({ "POST /desk/tickets/preview": refusal });
    const user = await open();
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    const summary = await screen.findByRole("alert");
    expect(summary).toHaveFocus();
    await user.click(within(summary).getByRole("link", { name: "item" }));
    expect(screen.getByRole("radio", { name: /Laptop/ })).toHaveFocus();
    expect(screen.getByRole("radio", { name: /Laptop/ })).toHaveAccessibleDescription(/is required/);
  });

  it("refuses what is no number before asking the server", async () => {
    const api = server();
    const user = await open();
    await user.type(screen.getByRole("textbox", { name: /estimate/ }), "about ten");
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("wants a number");
    expect(api.count("POST /desk/tickets/preview")).toBe(0);
  });

  it("names a future colleague where the type lets the caller file for somebody else", async () => {
    const api = server({}, { ...TYPE, may_file: false, may_file_for_others: true });
    const user = await open();
    const who = screen.getByRole("group", { name: "For whom" });
    expect(within(who).queryByRole("radio", { name: "Myself" })).not.toBeInTheDocument();
    await user.click(within(who).getByRole("radio", { name: "Somebody who has not arrived yet" }));
    await user.type(screen.getByRole("textbox", { name: "Full name" }), "Sam Doe");
    await user.type(screen.getByLabelText("Arrival date"), "2027-01-04");
    await user.type(screen.getByRole("textbox", { name: "Entity" }), "north");
    await expectNoA11yViolations();
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(api.count("POST /desk/tickets/preview")).toBe(1));
    expect(api.calls.find((c) => c.path === "/desk/tickets/preview")?.body).toMatchObject({
      for: { name: "Sam Doe", arrival_date: "2027-01-04", entity: "north" },
    });
  });
});

describe("answers", () => {
  it.each([
    ["12", 1200],
    ["12.5", 1250],
    ["1 200,05", 120005],
    ["12.345", null],
    ["-1", null],
    ["", null],
  ])("reads the amount %s", (typed, want) => expect(cents(typed)).toBe(want));

  it("sends nothing for no answer, and a required tick box as it stands", () => {
    const fields = [field("a", "text"), field("b", "multi_choice"), field("c", "boolean"), field("d", "boolean", { required: true })];
    expect(answers(fields, { a: "  ", b: [], c: false })).toEqual({ answers: { d: false }, invalid: [] });
  });
});
