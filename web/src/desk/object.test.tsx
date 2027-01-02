import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp, type Call, type Handler } from "../test/support";
import { answers, isObject } from "./form";

const l = (en: string) => ({ en, fr: `${en} (fr)` });
const OPTIONS = "GET /desk/types/device-issue/fields/device/options";

const TYPE = {
  key: "device-issue", kind: "request", title: l("Device issue"), description: l("A problem with a computer"),
  may_file: true, may_file_for_others: false, revision: 1,
  fields: [
    { key: "device", kind: "object", source: "requester_devices", label: l("Device"), help: {}, required: false, choices: [], share_with_provider: false },
    { key: "what", kind: "text", label: l("What"), help: {}, required: false, choices: [], share_with_provider: false },
  ],
};
const ONE = { id: "11111111-1111-4111-8111-111111111111", name: "lap-1", model: "Laptop 14", os: "Windows 11", serial: "S1" };
const TWO = { id: "22222222-2222-4222-8222-222222222222", name: "lap-2", model: "Laptop 16", os: "Windows 11", serial: "S2" };
const BOB = { id: "33333333-3333-4333-8333-333333333333", name: "lap-bob", model: "Laptop 13", os: "macOS 15", serial: "S3" };
const PREVIEW = { type: "device-issue", title: "Device issue", revision: 1, state: "open", approvals: [] };

function server(items: unknown[] | Handler, more: Record<string, Handler> = {}, type: object = TYPE) {
  return mockApi({
    ...defaultRoutes(meWith(["desk.use"])),
    "GET /desk/types/device-issue": type,
    "GET /desk/tickets": { items: [], total: 0, limit: 50, offset: 0 },
    "POST /desk/tickets/preview": PREVIEW,
    [OPTIONS]: typeof items === "function" ? items : { items },
    ...more,
  });
}

const open = async (locale: "en" | "fr" = "en") => {
  renderApp({ at: "/portal/new/device-issue", locale });
  await screen.findByRole("heading", { level: 1, name: locale === "en" ? "Device issue" : "Device issue (fr)" });
  return userEvent.setup();
};
const previewOf = (calls: Call[]) => calls.find((c) => c.path === "/desk/tickets/preview")?.body;

describe("an object field", () => {
  it("chooses the only device already, and it can be changed for words", async () => {
    const api = server([ONE]);
    const user = await open();
    const radio = await screen.findByRole("radio", { name: /lap-1 · Laptop 14 · Windows 11 · S1/ });
    await waitFor(() => expect(radio).toBeChecked());
    expect(api.calls.find((c) => c.path.endsWith("/options"))?.query.get("for")).toBeNull();
    await expectNoA11yViolations();
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toEqual({ type: "device-issue", answers: { device: { id: ONE.id } } }));

    await user.click(screen.getByRole("radio", { name: "None of these: I describe it" }));
    expect(radio).not.toBeChecked();
    await user.type(screen.getByRole("textbox", { name: "Describe the device" }), "the grey one");
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(api.count("POST /desk/tickets/preview")).toBe(2));
    expect(api.calls.filter((c) => c.path === "/desk/tickets/preview")[1]?.body).toMatchObject({ answers: { device: { text: "the grey one" } } });
  });

  it("lists several devices and chooses none by itself", async () => {
    const api = server([ONE, TWO]);
    const user = await open();
    const group = await screen.findByRole("group", { name: /Device/ });
    expect(within(group).getAllByRole("radio")).toHaveLength(3);
    expect(within(group).getAllByRole("radio").filter((r) => (r as HTMLInputElement).checked)).toHaveLength(0);
    await user.click(within(group).getByRole("radio", { name: /lap-2/ }));
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toEqual({ type: "device-issue", answers: { device: { id: TWO.id } } }));
  });

  it("says when there is no device and takes words", async () => {
    const api = server([]);
    const user = await open();
    expect(await screen.findByText("No device found for you. Describe it in words.")).toBeInTheDocument();
    await user.type(screen.getByRole("textbox", { name: "Describe the device" }), "my old PC");
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toEqual({ type: "device-issue", answers: { device: { text: "my old PC" } } }));
  });

  it("keeps the text box when the list cannot be loaded", async () => {
    server(() => ({ status: 403, body: { type: "urn:trica:problem:not-allowed", title: "x", status: 403 } }));
    await open();
    expect(await screen.findByText("The devices could not be loaded. Describe the device in words.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Describe the device" })).toBeEnabled();
  });

  it("is in French, labels included", async () => {
    server([]);
    await open("fr");
    expect(await screen.findByText("Aucun équipement trouvé pour vous. Décrivez-le avec des mots.")).toBeInTheDocument();
  });

  it("a plain text field still works beside it", async () => {
    const api = server([ONE]);
    const user = await open();
    await user.type(screen.getByRole("textbox", { name: /What/ }), "broken");
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toEqual({ type: "device-issue", answers: { device: { id: ONE.id }, what: "broken" } }));
  });
});

describe("filing for a colleague", () => {
  const BOBBY = { name: "Bob Durand", email: "bob@example.org" };
  const both = { ...TYPE, may_file: true, may_file_for_others: true };
  const people = (call: Call) => (call.query.get("q") === "bob" || call.query.get("q") === "bob@example.org" ? { items: [BOBBY] } : { items: [] });
  const devices = (call: Call) => ({ items: call.query.get("for") === "bob@example.org" ? [BOB] : [ONE, TWO] });

  it("searches people from 3 characters, offers that colleague's devices and empties the choice when they change", async () => {
    const api = server(devices, { "GET /desk/people": people }, both);
    const user = await open();
    const group = await screen.findByRole("group", { name: "For whom" });
    await user.click(within(await screen.findByRole("group", { name: /Device/ })).getByRole("radio", { name: /lap-2/ }));
    await user.click(within(group).getByRole("radio", { name: "A colleague" }));
    const search = screen.getByRole("textbox", { name: "Name or e-mail address" });
    await user.type(search, "bo");
    await new Promise((r) => setTimeout(r, 450));
    expect(api.count("GET /desk/people")).toBe(0);
    await user.type(search, "b");
    await user.click(await screen.findByRole("button", { name: "Bob Durand — bob@example.org" }, { timeout: 2000 }));
    expect(search).toHaveValue("bob@example.org");
    // Their devices, not the caller's, and nothing chosen before is kept.
    const bobs = await screen.findByRole("radio", { name: /lap-bob/ });
    await waitFor(() => expect(bobs).toBeChecked());
    expect(screen.queryByRole("radio", { name: /lap-2/ })).not.toBeInTheDocument();
    expect(api.calls.filter((c) => c.path.endsWith("/options")).some((c) => c.query.get("for") === "bob@example.org")).toBe(true);
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toMatchObject({ for: { email: "bob@example.org" }, answers: { device: { id: BOB.id } } }));
  });

  it("still takes an address the inventory does not know", async () => {
    const api = server(() => ({ items: [] }), { "GET /desk/people": { items: [] } }, both);
    const user = await open();
    await user.click(within(await screen.findByRole("group", { name: "For whom" })).getByRole("radio", { name: "A colleague" }));
    await user.type(screen.getByRole("textbox", { name: "Name or e-mail address" }), "new.person@example.org");
    expect(await screen.findByText("Nobody found: the address you typed is used as it is.", {}, { timeout: 2000 })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Check who will approve" }));
    await waitFor(() => expect(previewOf(api.calls)).toMatchObject({ for: { email: "new.person@example.org" } }));
  });

  it("offers nothing of the inventory for somebody who has not arrived", async () => {
    const api = server(devices, {}, both);
    const user = await open();
    await screen.findByRole("radio", { name: /lap-1/ });
    const before = api.count(OPTIONS);
    await user.click(within(screen.getByRole("group", { name: "For whom" })).getByRole("radio", { name: "Somebody who has not arrived yet" }));
    expect(await screen.findByText("Choose a colleague first, or describe the device in words.")).toBeInTheDocument();
    expect(api.count(OPTIONS)).toBe(before);
    expect(screen.queryByRole("radio", { name: /lap-1/ })).not.toBeInTheDocument();
  });
});

describe("answers of an object field", () => {
  const f = [{ key: "device", kind: "object", label: l("Device"), help: {}, required: false, choices: [], share_with_provider: false }];
  const v = (id: string, text: string, words: boolean) => ({ device: { id, text, words } });
  it("sends the id, or the words, never both, and nothing for none", () => {
    expect(answers(f, v("a", "", false)).answers).toEqual({ device: { id: "a" } });
    expect(answers(f, v("a", "ignored", false)).answers).toEqual({ device: { id: "a" } });
    expect(answers(f, v("", " words ", true)).answers).toEqual({ device: { text: "words" } });
    expect(answers(f, v("", "  ", true)).answers).toEqual({});
    expect(answers(f, {}).answers).toEqual({});
    expect(isObject("x")).toBe(false);
  });
});

describe("a ticket that names a device", () => {
  const ticket = (object: object | undefined, value: object) => ({
    id: "0b000000-0000-4000-8000-000000000001", key: "REQ-000001", kind: "request", type: "device-issue", title: "Device issue",
    state: "open", version: 1, created_at: "2026-12-01T09:00:00Z", updated_at: "2026-12-02T10:00:00Z",
    requester_email: "sam@example.test", requester_name: "Sam", filed_via: "portal",
    answers: [{ field: "device", kind: "object", label: l("Device"), value, choices: [], ...(object ? { object } : {}) }],
    approvals: [], tasks: [], comments: [], duplicates: [], allowed: ["comment"], blocked: [],
  });
  const copy = { ...ONE, openable: false };
  const show = async (t: object, portalOnly = false) => {
    mockApi({
      ...defaultRoutes(meWith(["desk.use", "read"])),
      "GET /ui-config.json": { oidc: null, desk: { portal_only: portalOnly, console_url: "" } },
      "GET /desk/tickets/REQ-000001": t,
    });
    renderApp({ at: "/portal/tickets/REQ-000001" });
    await screen.findByRole("heading", { level: 1, name: "Device issue" });
  };

  it("shows the four values as they were filed, without a link for a reader who may not open it", async () => {
    await show(ticket(copy, ONE));
    const card = screen.getByRole("region", { name: "The request" });
    for (const v of ["lap-1", "Laptop 14", "Windows 11", "S1"]) expect(within(card).getByText(v)).toBeInTheDocument();
    expect(within(card).queryByRole("link")).not.toBeInTheDocument();
    expect(within(card).queryByText(ONE.id)).not.toBeInTheDocument();
  });

  it("links the device to its page for a reader who may open it", async () => {
    await show(ticket({ ...copy, openable: true }, ONE));
    expect(await screen.findByRole("link", { name: "Open in the inventory" })).toHaveAttribute("href", `/objects/${ONE.id}`);
  });

  it("never links on the portal listener", async () => {
    await show(ticket({ ...copy, openable: true }, ONE), true);
    expect(screen.getByText("lap-1")).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 150)); // the settings of the server have arrived by now
    expect(screen.queryByRole("link", { name: "Open in the inventory" })).not.toBeInTheDocument();
  });

  it("shows words as they were written", async () => {
    await show(ticket(undefined, { text: "the grey one" }));
    expect(screen.getByText("the grey one")).toBeInTheDocument();
  });
});
