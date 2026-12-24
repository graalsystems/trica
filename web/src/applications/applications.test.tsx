import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ApplicationMap } from "../api/types";
import { expectNoA11yViolations } from "../test/axe";
import { defaultRoutes, mockApi, problem, renderApp, type Call } from "../test/support";
import recorded from "./testdata/appmap-api.json";

// The answers are the server's own (TestApplicationMapRecordedForTheUI).
const answers = recorded as unknown as Record<"all" | "undeclared" | "unevidenced", ApplicationMap>;

function routes() {
  return {
    ...defaultRoutes(),
    "GET /applications/map": (c: Call) => answers[(c.query.get("filter") ?? "all") as keyof typeof answers],
  };
}

const rowOf = (name: string) => within(screen.getByRole("table", { name: "Applications" })).getByRole("row", { name: new RegExp(`^${name}`) });
const cell = (name: string, label: string) => rowOf(name).querySelector(`[data-label="${label}"]`)?.textContent;
const names = () => [...document.querySelectorAll("tr[data-application]")].map((r) => r.getAttribute("data-application"));

describe("the Applications list", () => {
  it("shows owner, instances, worst health and the number of declared and evidenced links", async () => {
    mockApi(routes());
    renderApp({ at: "/applications" });
    expect(await screen.findByRole("table", { name: "Applications" })).toBeInTheDocument();
    expect(names()).toEqual(["billing", "identity", "reports", "shop"]);
    expect(cell("Shop", "Owner")).toBe("team-web");
    expect(cell("Shop", "Instances")).toBe("2dev 1, prod 1");
    expect(cell("Shop", "Worst health")).toContain("Degraded");
    expect(cell("Shop", "Declared links")).toBe("2");
    expect(cell("Shop", "Evidenced links")).toBe("1");
    expect(cell("Billing", "Declared links")).toBe("1");
    expect(cell("Billing", "Evidenced links")).toBe("3");
    expect(cell("Identity", "Instances")).toBe("0");
    expect(cell("Identity", "Worst health")).toBe("—");
    expect(within(rowOf("Shop")).getByText("commerce · High criticality · Self-hosted")).toBeInTheDocument();
    expect(within(rowOf("Shop")).getByRole("link", { name: "Shop" })).toHaveAttribute("href", "/objects/%3Cshop%3E");
  });

  it("asks the server for evidence without declaration, and names the links", async () => {
    const api = mockApi(routes());
    renderApp({ at: "/applications" });
    await screen.findByRole("table", { name: "Applications" });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Links" }), "undeclared");
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("columnheader", { name: "Matching links" });
    expect(api.calls.filter((c) => c.path === "/applications/map").at(-1)?.query.get("filter")).toBe("undeclared");
    expect(within(rowOf("Billing")).getByText("uses Identity")).toBeInTheDocument();
    expect(within(rowOf("Billing")).getByText("used by Reports")).toBeInTheDocument();
    expect(names()).not.toContain("shop");
  });

  it("keeps only the declared links nothing shows", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?filter=unevidenced" });
    await screen.findByRole("table", { name: "Applications" });
    expect(names()).toEqual(["identity", "shop"]);
    expect(within(rowOf("Shop")).getByText("uses Identity")).toBeInTheDocument();
  });

  it("filters by domain and hosting from the address", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?domain=finance&hosting=self" });
    await screen.findByRole("table", { name: "Applications" });
    expect(names()).toEqual(["billing", "reports"]);
    expect(screen.getByRole("status")).toHaveTextContent("2 applications");
  });

  it("says why the list is empty", async () => {
    mockApi({ ...routes(), "GET /applications/map": { applications: [], links: [], notes: { unresolved: 0 } } });
    renderApp({ at: "/applications" });
    expect(await screen.findByText("No application is recorded, or none you may read.")).toBeInTheDocument();
  });

  it("shows a refusal as a refusal", async () => {
    mockApi({ ...routes(), "GET /applications/map": problem(403, "forbidden") });
    renderApp({ at: "/applications" });
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  it("is reached from the navigation, in French too", async () => {
    mockApi(routes());
    renderApp({ at: "/applications", locale: "fr" });
    await screen.findByRole("table", { name: "Applications" });
    expect(screen.getByRole("link", { name: "Applications" })).toHaveAttribute("aria-current", "page");
    expect(within(screen.getByRole("table", { name: "Applications" })).getByRole("columnheader", { name: "Santé la pire" })).toBeInTheDocument();
  });

  it("has no accessibility violation", async () => {
    mockApi(routes());
    renderApp({ at: "/applications?filter=undeclared" });
    await screen.findByRole("table", { name: "Applications" });
    await expectNoA11yViolations();
  });
});
