import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// The portal is its own chunk, and takes nothing of the console's heavy pages with it:
// the application imports it lazily, and it imports neither the topology nor the graph.
describe("the portal chunk", () => {
  const files = readdirSync(__dirname).filter((f) => /\.(ts|tsx)$/.test(f) && !/\.test\./.test(f));

  it("is imported lazily by the application, and not otherwise", () => {
    const app = readFileSync(join(__dirname, "../App.tsx"), "utf8");
    expect(app).toContain('import("./desk/PortalShell")');
    expect(app).not.toMatch(/from\s+["']\.\/desk\/PortalShell["']/);
  });

  it.each(files)("%s imports none of the topology, graph or rack pages", (f) => {
    const src = readFileSync(join(__dirname, f), "utf8");
    const imports = [...src.matchAll(/(?:from|import)\s*\(?\s*["']([^"']+)["']/g)].map((m) => m[1] ?? "");
    expect(imports.filter((i) => /cytoscape|\/(topology|racks|applications)\//.test(i))).toEqual([]);
  });
});
