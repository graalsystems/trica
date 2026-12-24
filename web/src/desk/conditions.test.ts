/// <reference types="node" />
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

import { type Answers, type Condition, holds } from "./conditions";

interface Vector extends Answers {
  name: string;
  condition: Condition;
  want: boolean;
}

// Read at run time, not imported: the image build type-checks web/ without the Go tree.
const vectors = JSON.parse(
  readFileSync(resolve(__dirname, "../../../internal/desk/testdata/conditions.json"), "utf8"),
) as Vector[];

describe("desk conditions", () => {
  it.each(vectors)("$name", ({ condition, values, tags, want }) => {
    expect(holds(condition, { values, tags })).toBe(want);
  });

  it("covers every operator", () => {
    const ops = new Set(vectors.flatMap((v) => Object.keys(v.condition)));
    expect([...ops].sort()).toEqual(
      ["all", "any", "equals", "gt", "gte", "has_tag", "in", "lt", "lte", "not_in", "present"],
    );
  });

  it("refuses an operator outside the language", () => {
    expect(() => holds({ matches: { a: "b" } } as unknown as Condition, { values: {} })).toThrow("unknown operator");
  });
});
