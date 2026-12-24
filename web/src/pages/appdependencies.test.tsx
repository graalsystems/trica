import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ApplicationMap, ImpactView, ObjectView } from "../api/types";
import recordedMap from "../applications/testdata/appmap-api.json";
import recordedImpact from "../applications/testdata/impact-api.json";
import { ID, page, searchSw } from "../test/fixtures";
import { expectNoA11yViolations } from "../test/axe";
import { defaultRoutes, mockApi, problem, renderApp, type Call } from "../test/support";
import { graphEnv } from "../topology/graph";

// The server's own answers (TestApplicationMapRecordedForTheUI), centred on
// billing, under an id an address can hold.
const APP = "00000000-0000-4000-8000-0000000000b1";
const named = <T,>(v: unknown): T => JSON.parse(JSON.stringify(v).replaceAll("<billing>", APP)) as T;
const focus = named<ApplicationMap>(recordedMap.focus);
const impact = named<ImpactView>(recordedImpact);

const app: ObjectView = {
  id: APP,
  type: "application",
  display: "Billing",
  status: "active",
  attributes: { name: "billing" },
  created_at: "2026-10-01T08:00:00Z",
  last_seen: "2026-10-26T06:00:00Z",
  observed: true,
};

function routes() {
  return {
    ...defaultRoutes(),
    [`GET /objects/${APP}`]: app,
    [`GET /objects/${APP}/relations`]: page([]),
    [`GET /objects/${APP}/timeline`]: page([]),
    [`GET /objects/${APP}/provenance`]: { object_id: APP, attributes: [] },
    [`GET /objects/${APP}/faces`]: { faces: [], parts: [], truncated: false },
    "GET /search": { ...searchSw, total: 0, items: [] },
    "GET /applications/map": focus,
    "GET /impact": impact,
  };
}

beforeEach(() => {
  graphEnv.headless = true;
  graphEnv.layout = "preset";
});
afterEach(() => {
  graphEnv.headless = false;
  graphEnv.layout = "elk";
});

const table = (name: string) => screen.findByRole("table", { name });

describe("the Dependencies card of an application", () => {
  it("lists both directions, declared links apart from the evidence", async () => {
    const api = mockApi(routes());
    renderApp({ at: `/objects/${APP}` });
    const uses = await table("Depends on");
    expect(within(within(uses).getByRole("row", { name: /^Identity/ })).getByText("evidence only")).toBeInTheDocument();
    const needed = await table("Needed by");
    const rows = [...needed.querySelectorAll("tr[data-declared]")];
    expect(rows.map((r) => [r.querySelector("th")?.textContent, r.getAttribute("data-declared")])).toEqual([
      ["Shop", "true"],
      ["Reports", "false"],
    ]);
    // A pair with a declaration and evidence is one row that says both.
    const shop = within(needed).getByRole("row", { name: /^Shop/ });
    expect(within(shop).getByText("moves impact")).toBeInTheDocument();
    expect(within(shop).getByText(/image registry \(1\)/)).toBeInTheDocument();
    expect(within(needed).getByText(/a declaration in the catalogue/)).toBeInTheDocument();
    const query = api.calls.find((c: Call) => c.path === "/applications/map")?.query;
    expect([query?.get("id"), query?.get("evidence")]).toEqual([APP, "true"]);
  });

  it("opens the relations behind a link, with their reason and source", async () => {
    mockApi(routes());
    renderApp({ at: `/objects/${APP}` });
    const uses = await table("Depends on");
    await userEvent.click(within(uses).getByText("1 relation"));
    expect(within(uses).getByText("a resource of the identity application")).toBeVisible();
    expect(within(uses).getByText(/from kubernetes:test/)).toBeVisible();
    expect(within(uses).getByRole("link", { name: "billing/api/prod/x" })).toBeInTheDocument();
  });

  it("says what goes down with the application", async () => {
    const api = mockApi(routes());
    renderApp({ at: `/objects/${APP}` });
    expect(await screen.findByText("1 other application goes down.")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "If this application fails" })).getByRole("link", { name: "Shop" })).toBeInTheDocument();
    const query = api.calls.find((c) => c.path === "/impact")?.query;
    expect([query?.get("objects"), query?.get("types")]).toEqual([APP, "application"]);
  });

  it("says so when there is no link and no impact", async () => {
    mockApi({
      ...routes(),
      "GET /applications/map": { applications: [], links: [], notes: { unresolved: 0 } },
      "GET /impact": { ...impact, down_by_type: {}, items: [], total: 0 },
    });
    renderApp({ at: `/objects/${APP}` });
    expect(await screen.findByText("No link with another application is recorded.")).toBeInTheDocument();
    expect(await screen.findByText(/No other application goes down or degrades/)).toBeInTheDocument();
  });

  it("explains an application the graph does not hold yet", async () => {
    mockApi({ ...routes(), "GET /impact": problem(404, "not-found") });
    renderApp({ at: `/objects/${APP}` });
    expect(await screen.findByText(/The impact cannot be computed yet/)).toBeInTheDocument();
  });

  it("is not on another object", async () => {
    const api = mockApi(defaultRoutes());
    renderApp({ at: `/objects/${ID.swA1}` });
    await screen.findByRole("heading", { level: 1 });
    expect(screen.queryByRole("heading", { name: "Dependencies" })).not.toBeInTheDocument();
    expect(api.count("GET /applications/map")).toBe(0);
  });

  it("has no accessibility violation", async () => {
    mockApi(routes());
    renderApp({ at: `/objects/${APP}` });
    await table("Needed by");
    await screen.findByText("1 other application goes down.");
    await expectNoA11yViolations();
  });
});
