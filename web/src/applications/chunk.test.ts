import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// The list must open without loading the graph engine.
describe("the list chunk", () => {
  const files = readdirSync(__dirname).filter((f) => /\.(ts|tsx)$/.test(f) && !/\.test\./.test(f));

  it("sees its own sources", () => {
    expect(files).toContain("ApplicationsPage.tsx");
  });

  it.each(files)("%s imports neither the graph module nor cytoscape", (f) => {
    const src = readFileSync(join(__dirname, f), "utf8");
    // A lazy import() is a chunk of its own: only static imports count.
    const imports = [...src.matchAll(/(?:from|^import)\s+["']([^"']+)["']/gm)].map((m) => m[1] ?? "");
    expect(imports.filter((i) => /(^|\/)graph(\.ts)?$/.test(i) || /cytoscape/.test(i))).toEqual([]);
  });
});
