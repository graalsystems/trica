import type { Catalogue, TypeRef } from "./api";

type Category = Catalogue["categories"][number];

/**
 * A text as it is searched: accents, case and ligatures aside. "Órdinateur", "ordinateur" and
 * "ORDINATEUR" are one word, as are "œuvre" and "oeuvre".
 */
export function normalise(text: string): string {
  return text
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .replace(/œ/gi, "oe")
    .replace(/æ/gi, "ae")
    .toLowerCase()
    .trim();
}

/** The words of a query: each must be found, in any order. Empty for a blank query. */
export function words(query: string): string[] {
  return normalise(query).split(/\s+/).filter(Boolean);
}

const all = (label: Record<string, string> | undefined): string[] => Object.values(label ?? {});

/**
 * Whether a type answers the words: every word is in its title, description, category title
 * or keywords, in any language of the definitions, whatever the language of the page.
 */
export function matches(type: TypeRef, category: Category | undefined, query: string[]): boolean {
  if (query.length === 0) return true;
  const hay = normalise(
    [...all(type.title), ...all(type.description), ...all(category?.title), ...Object.values(type.keywords ?? {}).flat()].join(" \n "),
  );
  return query.every((w) => hay.includes(w));
}

export interface Group {
  /** The category key; "" for the last group, the types without a (known) category. */
  key: string;
  category?: Category;
  types: TypeRef[];
}

/**
 * The types under their categories, in the declared order. A category with no type is left
 * out. Types with no category, or one that is not declared, go to a last group with no
 * category: the page titles it "Other" only when there are categories to tell it from.
 */
export function group(types: TypeRef[], categories: Category[]): Group[] {
  const declared = new Set(categories.map((c) => c.key));
  const out: Group[] = categories
    .map((category) => ({ key: category.key, category, types: types.filter((t) => t.category === category.key) }))
    .filter((g) => g.types.length > 0);
  const rest = types.filter((t) => !t.category || !declared.has(t.category));
  if (rest.length > 0) out.push({ key: "", types: rest });
  return out;
}

/** The tickets that are still going on: not resolved, closed, rejected nor cancelled. */
export const FINISHED = ["resolved", "closed", "rejected", "cancelled"];
export const isOpen = (state: string): boolean => !FINISHED.includes(state);
