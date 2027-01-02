import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp } from "../test/support";

const SSO = { issuer: "https://id.example.test", client_id: "portal", scopes: ["openid"], bearer: "access_token" };

const config = (desk: object | null) => ({ oidc: SSO, ...(desk ? { desk } : {}) });
const ON = { portal_only: false, console_url: "" };
const PORTAL = { portal_only: true, console_url: "" };

const TYPE = { kind: "request", keywords: {}, general: false, may_file: true, may_file_for_others: false, description: { en: "A computer from the standard list", fr: "Un poste de la liste" } };
const TYPES = {
  revision: 1,
  categories: [],
  types: [
    { ...TYPE, key: "standard-hardware", title: { en: "Standard hardware", fr: "Matériel standard" } },
    { ...TYPE, key: "for-others", title: { en: "Onboarding kit", fr: "Kit d’arrivée" }, may_file: false, may_file_for_others: true },
  ],
};
const TICKET = {
  id: "0b000000-0000-4000-8000-000000000001", key: "REQ-000001", kind: "request", type: "standard-hardware", title: "Laptop A",
  state: "awaiting_approval", version: 1, created_at: "2026-12-01T09:00:00Z", updated_at: "2026-12-02T10:00:00Z",
};
const DESK = {
  "GET /desk/types": TYPES,
  "GET /desk/tickets": { items: [TICKET, { ...TICKET, id: "0b000000-0000-4000-8000-000000000002", key: "REQ-000002", state: "brand_new" }], total: 2, limit: 50, offset: 0 },
};

function server(actions: string[], desk: object | null = ON, more: Record<string, object> = {}) {
  return mockApi({ ...defaultRoutes(meWith(actions)), "GET /ui-config.json": config(desk), ...DESK, ...more });
}

/** What the portal may call: its listener serves nothing else (ADR 0079). */
const onPortal = (path: string) => path === "/me" || path === "/ui-config.json" || path.startsWith("/desk/");

describe("the portal", () => {
  it("a requester is taken there, sees no console navigation and calls nothing of the inventory", async () => {
    const api = server(["desk.use"]);
    renderApp({ at: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "New request" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Service desk" })).toHaveAttribute("href", "/portal");
    expect(screen.queryByRole("link", { name: "Objects" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Console" })).not.toBeInTheDocument();
    expect(screen.queryByRole("search")).not.toBeInTheDocument();
    expect(api.calls.map((c) => c.path).filter((p) => !onPortal(p))).toEqual([]);
    await expectNoA11yViolations();
  });

  it("an address of the console leads a requester there too", async () => {
    server(["desk.use"]);
    renderApp({ at: "/objects" });
    expect(await screen.findByRole("heading", { level: 1, name: "New request" })).toBeInTheDocument();
  });

  it("on the portal listener a reader of the inventory gets the portal, with no way to a console that is not there", async () => {
    const api = server(["read", "desk.use"], PORTAL);
    renderApp({ at: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "New request" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Console" })).not.toBeInTheDocument();
    expect(api.calls.map((c) => c.path).filter((p) => !onPortal(p))).toEqual([]);
  });

  it("links a reader to the console: where the server says it is, or here", async () => {
    server(["read", "desk.use"], { portal_only: true, console_url: "https://console.example.test" });
    renderApp({ at: "/portal" });
    expect(await screen.findByRole("link", { name: "Console" })).toHaveAttribute("href", "https://console.example.test");
  });

  it("the console has one entry to it, for who may use it on a server that has a desk", async () => {
    server(["read", "desk.use"]);
    renderApp({ at: "/discrepancies" });
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Service desk" })).toHaveAttribute("href", "/portal");
  });

  it.each([
    ["without a desk", ["read", "desk.use"], null],
    ["without the right", ["read"], ON],
  ])("the console has no entry %s", async (_name, actions, desk) => {
    server(actions, desk);
    renderApp({ at: "/discrepancies" });
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).queryByRole("link", { name: "Service desk" })).not.toBeInTheDocument();
  });

  it("says once that a caller with no right has none, and lets them sign out", async () => {
    const api = server([], PORTAL);
    renderApp({ at: "/portal" });
    expect(await screen.findByRole("heading", { level: 1, name: "No access to the service desk" })).toBeInTheDocument();
    expect(api.calls.map((c) => c.path).filter((p) => !onPortal(p))).toEqual([]);
    await expectNoA11yViolations();
    await userEvent.setup().click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
  });

  it("is in French for a French reader", async () => {
    server(["desk.use"], PORTAL);
    renderApp({ at: "/portal", locale: "fr" });
    expect(await screen.findByRole("heading", { level: 1, name: "Nouvelle demande" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Assistance" })).toBeInTheDocument();
  });

  it.each([
    ["at a portal address", "/portal", ON],
    ["on the portal listener", "/", PORTAL],
  ])("offers single sign-on only %s", async (_name, at, desk) => {
    server([], desk);
    renderApp({ signedIn: false, at });
    expect(await screen.findByRole("button", { name: "Sign in with SSO" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Access token")).not.toBeInTheDocument();
    // The title is set by an effect, which may run after the button is found.
    await waitFor(() => expect(document.title).toBe("Sign in · trica"));
    await expectNoA11yViolations();
  });

  it("the console keeps the form for a token", async () => {
    server([], ON);
    renderApp({ signedIn: false, at: "/" });
    expect(await screen.findByLabelText("Access token")).toBeInTheDocument();
  });

  it("a portal without single sign-on says so, and takes no token", async () => {
    mockApi({ ...defaultRoutes(), "GET /ui-config.json": { oidc: null, desk: PORTAL } });
    renderApp({ signedIn: false, at: "/portal" });
    expect(await screen.findByRole("alert")).toHaveTextContent("Single sign-on is not configured");
    expect(screen.queryByLabelText("Access token")).not.toBeInTheDocument();
  });

  it("lists what the caller may ask for", async () => {
    server(["desk.use"]);
    renderApp({ at: "/portal" });
    expect(await screen.findByRole("heading", { level: 3, name: "Standard hardware" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 3, name: "Onboarding kit" })).toBeInTheDocument();
    expect(screen.getAllByText("Only on behalf of somebody else.")).toHaveLength(1);
    await expectNoA11yViolations();
  });

  it("says so when there is nothing to ask for", async () => {
    server(["desk.use"], ON, { "GET /desk/types": { revision: 0, categories: [], types: [] } });
    renderApp({ at: "/portal" });
    expect(await screen.findByText("There is nothing you may request yet.")).toBeInTheDocument();
  });

  it("lists the caller's requests with their state in words, and an unknown state as sent", async () => {
    const api = server(["desk.use"]);
    renderApp({ at: "/portal" });
    await userEvent.setup().click(await screen.findByRole("link", { name: "My requests" }));
    expect(await screen.findByText("REQ-000001")).toBeInTheDocument();
    expect(screen.getByText("Awaiting approval")).toBeInTheDocument();
    expect(screen.getByText("brand_new")).toBeInTheDocument();
    expect(api.calls.find((c) => c.path === "/desk/tickets")?.query.get("scope")).toBe("mine");
    await expectNoA11yViolations();
  });

  it("offers to file a first request when there is none", async () => {
    server(["desk.use"], ON, { "GET /desk/tickets": { items: [], total: 0, limit: 50, offset: 0 } });
    renderApp({ at: "/portal/tickets" });
    expect(await screen.findByText("You have no request yet.")).toBeInTheDocument();
  });

});
