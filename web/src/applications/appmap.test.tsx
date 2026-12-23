import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { AppNode, ApplicationMap } from "../api/types";
import { createCytoscape, graphEnv, PAPER_PALETTE } from "../topology/graph";
import { expectNoA11yViolations } from "../test/axe";
import { defaultRoutes, mockApi, renderApp, type Call } from "../test/support";
import { appStylesheet, hubsOf, toElements, visibleMap } from "./appgraph";
import recorded from "./testdata/appmap-api.json";

const answers = recorded as unknown as Record<"all" | "undeclared" | "unevidenced", ApplicationMap>;
const text = { health: (h: string) => h, link: () => "x" };

beforeEach(() => {
  graphEnv.headless = true;
  graphEnv.layout = "preset";
});
afterEach(() => {
  graphEnv.headless = false;
  graphEnv.layout = "elk";
});

const routes = () => ({
  ...defaultRoutes(),
  "GET /applications/map": (c: Call) => answers[(c.query.get("filter") ?? "all") as keyof typeof answers],
});

describe("the elements of the application map", () => {
  it("draws one node per application and one edge per link, declared or evidence", () => {
    const els = toElements(visibleMap(answers.all, { evidence: true, hubs: false }), text);
    const nodes = els.filter((e) => !e.data.source);
    const edges = els.filter((e) => e.data.source);
    expect(nodes.map((n) => n.data.id)).toEqual(["<billing>", "<identity>", "<reports>", "<shop>"]);
    expect(nodes.find((n) => n.data.id === "<shop>")?.data.label).toBe("Shop\nDegraded");
    expect(nodes.find((n) => n.data.id === "<billing>")?.data.label).toBe("Billing");
    expect(edges.map((e) => `${e.data.id} ${String(e.classes)}`)).toEqual([
      "<billing>><identity> evidence",
      "<reports>><billing> evidence",
      "<shop>><billing> declared",
      "<shop>><identity> declared",
    ]);
  });

  it("tells a declared link from evidence by the line, not only the colour", () => {
    const cy = createCytoscape(null, {
      elements: toElements(visibleMap(answers.all, { evidence: true, hubs: false }), text),
      style: appStylesheet(PAPER_PALETTE),
    });
    expect(cy.edges(".declared")[0]!.style("line-style")).toBe("solid");
    expect(cy.edges(".evidence")[0]!.style("line-style")).toBe("dashed");
    cy.destroy();
  });

  it("leaves the evidence out until it is asked for", () => {
    expect(visibleMap(answers.all, { evidence: false, hubs: false }).links.map((l) => l.declared)).toEqual([true, true]);
  });

  it("sets hub applications aside, and draws them when asked", () => {
    const app = (id: string): AppNode => ({ id, name: id, display: id, instances: {}, links_in: 0, links_out: 0 });
    const users = ["a", "b", "c", "d"];
    const map: ApplicationMap = {
      applications: ["sso", ...users].map(app),
      links: users.map((from) => ({ from, to: "sso", kinds: { relies_on: 1 }, evidence: {}, declared: false, confidence: "deduced" })),
      notes: { unresolved: 0 },
    };
    expect(hubsOf(map).map((h) => [h.app.id, h.users])).toEqual([["sso", 4]]);
    expect(visibleMap(map, { evidence: true, hubs: false })).toMatchObject({ links: [] });
    expect(visibleMap(map, { evidence: true, hubs: false }).applications.map((a) => a.id)).toEqual(users);
    expect(visibleMap(map, { evidence: true, hubs: true }).links).toHaveLength(4);
    // Three users are no hub, however small the map.
    expect(hubsOf({ ...map, links: map.links.slice(1) })).toEqual([]);
  });
});

describe("the Map tab", () => {
  const canvas = () => screen.getByRole("img", { name: /^Application map/ });

  it("opens from the address, shows the declared links, then the evidence", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?tab=map" });
    const table = await screen.findByRole("table", { name: "Links of the map" });
    expect(canvas()).toHaveAttribute("data-edges", "2");
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    await userEvent.click(screen.getByRole("checkbox", { name: "Show evidence links" }));
    expect(canvas()).toHaveAttribute("data-edges", "4");
    expect(within(screen.getByRole("table", { name: "Links of the map" })).getAllByRole("cell", { name: "evidence" })).toHaveLength(2);
    await expectNoA11yViolations();
  });

  it("draws the evidence under the filter that keeps nothing else", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?tab=map&filter=undeclared" });
    await screen.findByRole("table", { name: "Links of the map" });
    expect(canvas()).toHaveAttribute("data-edges", "2");
    expect(screen.getByRole("checkbox", { name: "Show evidence links" })).toBeChecked();
  });

  it("keeps to the applications of the domain filter", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?tab=map&domain=finance" });
    await screen.findByRole("tabpanel");
    await screen.findByText("No link to draw with these options.");
    expect(canvas()).toHaveAttribute("data-nodes", "2");
  });

  it("is chosen from the list", async () => {
    mockApi(routes());
    renderApp({ at: "/applications" });
    await userEvent.click(await screen.findByRole("tab", { name: "Map" }));
    expect(await screen.findByRole("table", { name: "Links of the map" })).toBeInTheDocument();
  });
});
