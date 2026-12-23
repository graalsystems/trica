// The health words of a component_instance on the views that list or head any
// object: the object page, the objects table and the children list.
import { screen, within } from "@testing-library/react";
import type { ObjectView, SchemaDoc } from "../api/types";
import { page, schema, searchSw } from "../test/fixtures";
import { defaultRoutes, mockApi, renderApp, type Call } from "../test/support";

const COMP = "00000000-0000-4000-8000-0000000000c1";
const obj = (n: number, type: string, display: string, attributes: Record<string, unknown> = {}, parent_id?: string): ObjectView => ({
  id: `00000000-0000-4000-8000-0000000003${String(n).padStart(2, "0")}`,
  type,
  display,
  status: "active",
  attributes,
  parent_id,
  created_at: "2026-10-01T08:00:00Z",
  observed: true,
});
const comp: ObjectView = { ...obj(0, "component", "app"), id: COMP };
const healthy = obj(1, "component_instance", "orion/app/a-healthy", { health: "Healthy" }, COMP);
const degraded = obj(2, "component_instance", "orion/app/b-degraded", { health: "Degraded" }, COMP);
const progressing = obj(3, "component_instance", "orion/app/c-progressing", { health: "Progressing" }, COMP);

const withInstances: SchemaDoc = {
  ...schema,
  types: [
    ...schema.types,
    {
      name: "component_instance",
      layer: "application",
      label: { en: "Instance", fr: "Instance" },
      description: "",
      display: "key",
      parents: ["component"],
      custom: false,
      identity: { strong: ["key"], weak: [] },
      attributes: [{ name: "health", kind: "string", label: { en: "Health", fr: "Santé" }, description: "", search: true, required: false, custom: false }],
    },
  ],
};

const forObject = (o: ObjectView) => ({
  [`GET /objects/${o.id}`]: o,
  [`GET /objects/${o.id}/relations`]: page([]),
  [`GET /objects/${o.id}/timeline`]: page([]),
  [`GET /objects/${o.id}/provenance`]: { object_id: o.id, attributes: [] },
  [`GET /objects/${o.id}/faces`]: { faces: [], parts: [], truncated: false },
});

const routes = () => ({ ...defaultRoutes(), "GET /schema": withInstances });

/** The word and tone of the health pill inside an element. */
function pillIn(el: Element): [string | null, string] {
  const pill = el.querySelector(".health-pill")!;
  return [pill.textContent, /pill-(\w+)/.exec(pill.className)![1]!];
}

describe("workload health words outside the application page", () => {
  it("heads an instance's object page with its word and tone", async () => {
    mockApi({ ...routes(), ...forObject(degraded) });
    renderApp({ at: `/objects/${degraded.id}` });
    await screen.findByRole("heading", { level: 1, name: degraded.display });
    await vi.waitFor(() => expect(pillIn(document.querySelector(".object-head-pills")!)).toEqual(["Health: Degraded", "danger"]));
  });

  it("shows the word and tone in the objects table", async () => {
    mockApi({ ...routes(), "GET /objects": (c: Call) => (c.query.get("type") === "site" ? page([]) : page([healthy, progressing])) });
    renderApp({ at: "/objects" });
    const row = async (o: ObjectView) => (await screen.findByRole("link", { name: o.display })).closest("tr")!;
    const [h, p] = [await row(healthy), await row(progressing)];
    await vi.waitFor(() => expect(pillIn(h)).toEqual(["Health: Healthy", "ok"]));
    expect(pillIn(p)).toEqual(["Health: Progressing", "warn"]);
  });

  it("shows, sorts and counts a component's instances by their words", async () => {
    mockApi({
      ...routes(),
      ...forObject(comp),
      "GET /search": (c: Call) => {
        const items = c.query.get("q") === `parent:"${COMP}"` ? [healthy, degraded, progressing] : [];
        return { ...searchSw, total: items.length, items };
      },
    });
    renderApp({ at: `/objects/${COMP}?tab=components` });
    const table = await screen.findByRole("table", { name: /of app/ });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((r) => [...pillIn(r), r.getAttribute("data-health")])).toEqual([
      ["Health: Degraded", "danger", "critical"],
      ["Health: Progressing", "warn", "warning"],
      ["Health: Healthy", "ok", "ok"],
    ]);
    expect(screen.getByText("3 components, 2 needing attention")).toBeInTheDocument();
  });
});
