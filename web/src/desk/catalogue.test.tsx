import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { CATEGORY_ICON_NAMES, CategoryIcon } from "./categoryIcons";
import { expectNoA11yViolations } from "../test/axe";
import { meWith } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp } from "../test/support";
import { group, isOpen, matches, normalise, words } from "./catalogue";
import type { Catalogue } from "./api";

type Type = Catalogue["types"][number];

const type = (key: string, more: Partial<Type> = {}): Type => ({
  key,
  kind: "request",
  title: { en: key },
  description: {},
  keywords: {},
  general: false,
  may_file: true,
  may_file_for_others: false,
  ...more,
});
const category = (key: string, icon = "star") => ({ key, title: { en: key.toUpperCase(), fr: `${key}-fr` }, description: { en: `About ${key}` }, icon });

const HARDWARE = type("hardware", {
  title: { en: "Standard hardware", fr: "Matériel standard" },
  description: { en: "A computer from the list" },
  category: "devices",
  keywords: { en: ["laptop", "pc"], fr: ["ordinateur", "poste œuvré"] },
});
const SOFTWARE = type("software", { title: { en: "Licence" }, description: { en: "Software you need" }, category: "apps" });
const INCIDENT = type("broken", { kind: "incident", title: { en: "Something is broken" }, category: "apps" });
const LOOSE = type("misc", { title: { en: "Anything else" }, general: true });
const CATALOGUE: Catalogue = {
  revision: 3,
  categories: [category("apps", "key"), category("devices", "laptop"), category("empty", "cloud")],
  types: [HARDWARE, LOOSE, SOFTWARE, INCIDENT],
};

const ticket = (n: number, state = "open") => ({
  id: `id-${n}`, key: `REQ-00000${n}`, kind: "request", type: "hardware", title: `Ticket ${n}`, state, version: 1,
  created_at: "2026-12-01T09:00:00Z", updated_at: `2026-12-0${n}T10:00:00Z`,
});

function show(catalogue: Catalogue, more: Record<string, object> = {}, locale: "en" | "fr" = "en") {
  const api = mockApi({
    ...defaultRoutes(meWith(["desk.use"])),
    "GET /desk/types": catalogue,
    "GET /desk/tickets": { items: [], total: 0, limit: 50, offset: 0 },
    "GET /desk/approvals": { items: [] },
    "GET /desk/tasks": { items: [] },
    ...more,
  });
  renderApp({ at: "/portal", locale });
  return api;
}

const cards = () => screen.queryAllByRole("heading", { level: 3 }).map((h) => h.textContent);
const search = () => screen.findByRole("searchbox", { name: "Search the requests" });

describe("the search helpers", () => {
  it.each([
    ["Órdinateur", "ordinateur"],
    ["ORDINATEUR", "ordinateur"],
    ["Ordinateur".normalize("NFD"), "ordinateur"],
    ["Façade", "facade"],
    ["Œuvre", "oeuvre"],
    ["  Poste  ", "poste"],
  ])("normalises %s", (input, want) => expect(normalise(input)).toBe(want));

  it("splits a query into words and reads a blank one as none", () => {
    expect(words("  Lap  TOP ")).toEqual(["lap", "top"]);
    expect(words("   ")).toEqual([]);
  });

  it("asks every word to be found, in title, description, category or keywords of any language", () => {
    const c = category("devices");
    for (const [q, want] of [
      ["", true],
      ["ORDINATEUR", true],
      ["laptop", true],
      ["devices", true], // the category title
      ["computer list", true], // two words, in the description
      ["oeuvre", true], // a ligature in a keyword
      ["laptop zebra", false],
      ["zebra", false],
    ] as const) {
      expect(matches(HARDWARE, c, words(q)), q).toBe(want);
    }
    expect(matches(type("bare"), undefined, words("bare"))).toBe(true); // no description, no keywords
  });

  it("groups in the declared order, leaves out the empty ones and puts the rest last", () => {
    const g = group(CATALOGUE.types, CATALOGUE.categories);
    expect(g.map((x) => [x.key, x.types.map((t) => t.key)])).toEqual([
      ["apps", ["software", "broken"]],
      ["devices", ["hardware"]],
      ["", ["misc"]],
    ]);
    // A category the definitions do not declare is no category.
    expect(group([type("a", { category: "ghost" })], [])).toEqual([{ key: "", types: [expect.objectContaining({ key: "a" })] }]);
  });

  it("knows which tickets are still going on", () => {
    expect(["awaiting_approval", "open", "in_progress", "on_hold", "brand_new"].every(isOpen)).toBe(true);
    expect(["resolved", "closed", "rejected", "cancelled"].some(isOpen)).toBe(false);
  });
});

describe("the home of the portal", () => {
  it("finds a type by a word only its keywords hold, whatever the case and the accents", async () => {
    show(CATALOGUE);
    const field = await search();
    for (const q of ["ordinateur", "ORDINATEUR", "Órdinateur", "PC"]) {
      await userEvent.clear(field);
      await userEvent.type(field, q);
      expect(cards(), q).toEqual(["Standard hardware"]);
    }
    await userEvent.clear(field);
    await userEvent.type(field, "zebra");
    expect(cards()).toEqual([]);
  });

  it("matches the keywords of every language whichever the page is in", async () => {
    show(CATALOGUE, {}, "fr");
    const field = await screen.findByRole("searchbox", { name: "Rechercher une demande" });
    await userEvent.type(field, "laptop"); // an English keyword on a French page
    expect(cards()).toEqual(["Matériel standard"]);
  });

  it("puts the types under their categories in the declared order, 'Other' last, and leaves out an empty category", async () => {
    show(CATALOGUE);
    await search();
    expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["APPS", "DEVICES", "Other"]);
    expect(screen.queryByText("EMPTY")).not.toBeInTheDocument();
    const apps = screen.getByRole("region", { name: "APPS" });
    expect(within(apps).getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual(["Licence", "Something is broken"]);
    expect(within(apps).getByText("About apps")).toBeInTheDocument();
    expect(apps.querySelector('[data-icon="key"]')).not.toBeNull();
    await expectNoA11yViolations();
  });

  it("hides a category that has no type left for the search", async () => {
    show(CATALOGUE);
    await userEvent.type(await search(), "licence");
    expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["APPS"]);
  });

  it("matches the title of a category", async () => {
    show(CATALOGUE);
    await userEvent.type(await search(), "devices");
    expect(cards()).toEqual(["Standard hardware"]);
  });

  it("shows the types of a file with no categories in one group, with no 'Other' heading", async () => {
    show({ revision: 1, categories: [], types: [type("a", { title: { en: "Alpha" } }), type("b", { title: { en: "Beta" } })] });
    await search();
    expect(cards()).toEqual(["Alpha", "Beta"]);
    expect(screen.queryByText("Other")).not.toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["Request types"]);
    await expectNoA11yViolations();
  });

  it("reads an answer without categories as a file without categories", async () => {
    show({ revision: CATALOGUE.revision, types: CATALOGUE.types } as Catalogue);
    await search();
    expect(cards()).toEqual(["Standard hardware", "Anything else", "Licence", "Something is broken"]);
    expect(screen.queryByText("Other")).not.toBeInTheDocument();
  });

  it("puts the search before 'Going on' and the categories, and hides 'Going on' while searching", async () => {
    show(CATALOGUE, { "GET /desk/approvals": { items: [{ id: "a1" }] } });
    const field = await search();
    const going = await screen.findByRole("heading", { level: 2, name: /going on/i });
    const first = screen.getAllByRole("heading", { level: 2 }).find((h) => h.id.startsWith("category-"))!;
    const before = (a: Node, b: Node) => Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(before(screen.getByRole("heading", { level: 1 }), field)).toBe(true);
    expect(before(field, going)).toBe(true);
    expect(before(going, first)).toBe(true);
    await userEvent.type(field, "licence");
    expect(screen.queryByRole("heading", { name: /going on/i })).not.toBeInTheDocument();
  });

  it("does not offer the general request when the caller may only file it for others", async () => {
    show({ ...CATALOGUE, types: [HARDWARE, { ...LOOSE, may_file: false, may_file_for_others: true }] });
    await userEvent.type(await search(), "zebra");
    expect(screen.getByText(/Nothing matches/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Anything else" })).not.toBeInTheDocument();
  });

  it("says nothing was found and offers the general request when the caller may file it", async () => {
    show(CATALOGUE);
    await userEvent.type(await search(), "zebra");
    expect(screen.getByText(/Nothing matches “zebra”\./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Anything else" })).toHaveAttribute("href", "/portal/new/misc");
  });

  it("offers nothing more when no general type is visible", async () => {
    show({ ...CATALOGUE, types: [HARDWARE] });
    await userEvent.type(await search(), "zebra");
    expect(screen.getByText(/Nothing matches/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Anything else" })).not.toBeInTheDocument();
    expect(screen.queryByText(/general request/)).not.toBeInTheDocument();
  });

  it("announces the number of results in a polite live region, in both languages", async () => {
    show(CATALOGUE);
    const field = await search();
    const status = screen.getByText(/requests? found/);
    expect(status).toHaveAttribute("role", "status");
    expect(status).toHaveTextContent("4 requests found");
    await userEvent.type(field, "licence");
    expect(status).toHaveTextContent(/^1 request found$/);
    await userEvent.clear(field);
    await userEvent.type(field, "zebra");
    expect(status).toHaveTextContent("No request found");
  });

  it("announces the results in French, with the singular and the zero", async () => {
    show(CATALOGUE, {}, "fr");
    const field = await screen.findByRole("searchbox", { name: "Rechercher une demande" });
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("4 demandes trouvées");
    await userEvent.type(field, "licence");
    expect(status).toHaveTextContent(/^1 demande trouvée$/);
    await userEvent.type(field, "zzz");
    expect(status).toHaveTextContent("Aucune demande trouvée");
  });

  it("does not take the focus on load, and takes it on '/'", async () => {
    show(CATALOGUE);
    const field = await search();
    expect(field).not.toHaveFocus();
    await userEvent.keyboard("/");
    expect(field).toHaveFocus();
    expect(field).toHaveValue(""); // the slash is the shortcut, not text
    await userEvent.keyboard("a/b");
    expect(field).toHaveValue("a/b"); // inside a field it is typing
    expect(screen.getByText(/Press \/ to search/)).toBeInTheDocument();
  });

  it("makes a card of what a type is for, with its kind as text and one link", async () => {
    show(CATALOGUE);
    await search();
    const items = screen.getAllByRole("listitem").filter((li) => li.classList.contains("card"));
    expect(items).toHaveLength(4);
    for (const li of items) expect(within(li).getAllByRole("link")).toHaveLength(1);
    const broken = items.find((li) => within(li).queryByText("Something is broken"))!;
    expect(within(broken).getByText("Incident")).toBeInTheDocument();
    const hardware = items.find((li) => within(li).queryByText("Standard hardware"))!;
    expect(within(hardware).getByText("Request")).toBeInTheDocument();
    expect(within(hardware).getByText("A computer from the list")).toBeInTheDocument();
    expect(within(hardware).getByRole("link")).toHaveAttribute("href", "/portal/new/hardware");
  });

  it("shows nothing about what is going on when there is nothing", async () => {
    show(CATALOGUE, { "GET /desk/tickets": { items: [ticket(1, "closed")], total: 1, limit: 50, offset: 0 } });
    await search();
    await waitFor(() => expect(screen.queryByText("What is going on")).not.toBeInTheDocument());
    expect(screen.queryByRole("heading", { name: "Your open requests" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "See all my requests" })).not.toBeInTheDocument();
  });

  it("lists the five latest open requests with their state, the counts and the links", async () => {
    const items = [1, 2, 3, 4, 5, 6].map((n) => ticket(n)).concat([ticket(7, "resolved")]);
    show(CATALOGUE, {
      "GET /desk/tickets": { items, total: 7, limit: 50, offset: 0 },
      "GET /desk/approvals": { items: [{}, {}] },
      "GET /desk/tasks": { items: [{}] },
    });
    const going = await screen.findByRole("region", { name: "What is going on" });
    const open = within(going).getAllByRole("link").filter((a) => a.getAttribute("href")?.startsWith("/portal/tickets/REQ"));
    expect(open.map((a) => a.getAttribute("href"))).toEqual([6, 5, 4, 3, 2].map((n) => `/portal/tickets/REQ-00000${n}`));
    expect(within(going).getAllByText("Open")).toHaveLength(5);
    expect(within(going).getByRole("link", { name: "See all my requests" })).toHaveAttribute("href", "/portal/tickets");
    expect(within(going).getByRole("link", { name: "2 approvals are waiting for you" })).toHaveAttribute("href", "/portal/approvals");
    expect(within(going).getByRole("link", { name: "1 task is waiting for you" })).toHaveAttribute("href", "/portal/work");
    await expectNoA11yViolations();
  });

  it("shows only the counts there are", async () => {
    show(CATALOGUE, { "GET /desk/approvals": { items: [{}] } });
    const going = await screen.findByRole("region", { name: "What is going on" });
    expect(within(going).getByRole("link", { name: "1 approval is waiting for you" })).toBeInTheDocument();
    expect(within(going).queryByText(/task/)).not.toBeInTheDocument();
    expect(within(going).queryByRole("heading", { name: "Your open requests" })).not.toBeInTheDocument();
  });

  it("loses only the part whose query fails, never the catalogue", async () => {
    show(CATALOGUE, {
      "GET /desk/tickets": { status: 500, body: { type: "about:blank", title: "boom", status: 500 } },
      "GET /desk/tasks": { items: [{}, {}] },
    });
    const going = await screen.findByRole("region", { name: "What is going on" });
    expect(within(going).getByRole("link", { name: "2 tasks are waiting for you" })).toBeInTheDocument();
    expect(within(going).queryByRole("link", { name: "See all my requests" })).not.toBeInTheDocument();
    expect(cards()).toHaveLength(4);
  });
});

describe("the icons", () => {
  it("draw every name of the closed list, and a neutral one for any other name", () => {
    expect(new Set(CATEGORY_ICON_NAMES).size).toBe(CATEGORY_ICON_NAMES.length);
    for (const name of CATEGORY_ICON_NAMES) {
      const { container, unmount } = render(<CategoryIcon name={name} />);
      expect(container.querySelector(`svg[data-icon="${name}"] path`), name).not.toBeNull();
      unmount();
    }
    const { container } = render(<CategoryIcon name="https://evil.example/x.svg" />);
    expect(container.querySelector('svg[data-icon="default"] path')).not.toBeNull();
    expect(container.querySelector("img, image, use")).toBeNull();
  });
});
