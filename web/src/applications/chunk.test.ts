import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// The list must open without loading the graph engine: the Map tab is a
// lazy chunk, and the only way to the graph.
const MAP = ["AppMap.tsx", "DependencyGraph.tsx", "appgraph.ts"];

describe("the list chunk", () => {
  const files = readdirSync(__dirname).filter((f) => /\.(ts|tsx)$/.test(f) && !/\.test\./.test(f));
  // A lazy import() is a chunk of its own: only static imports count.
  const importsOf = (f: string) => [...readFileSync(join(__dirname, f), "utf8").matchAll(/(?:from|^import)\s+["']([^"']+)["']/gm)].map((m) => m[1] ?? "");

  it("sees its own sources", () => {
    expect(files).toContain("ApplicationsPage.tsx");
    for (const f of MAP) expect(files).toContain(f);
  });

  it.each(files.filter((f) => !MAP.includes(f)))("%s imports neither the graph, cytoscape nor the map", (f) => {
    expect(importsOf(f).filter((i) => /(^|\/)(graph|appgraph|AppMap|DependencyGraph)(\.tsx?)?$/.test(i) || /cytoscape/.test(i))).toEqual([]);
  });

  it("the card of an application page loads no graph before it is drawn", () => {
    expect(importsOf("../pages/AppDependencies.tsx").filter((i) => /(^|\/)(graph|appgraph|AppMap|DependencyGraph)(\.tsx?)?$/.test(i) || /cytoscape/.test(i))).toEqual([]);
  });

  it("the map makes its graph with the topology's factory, not with cytoscape itself", () => {
    const src = readFileSync(join(__dirname, "appgraph.ts"), "utf8");
    expect(src).toContain("createCytoscape(");
    expect([...src.matchAll(/^import (?!type )[^;]*from "cytoscape[^"]*"/gm)]).toEqual([]);
  });
});
