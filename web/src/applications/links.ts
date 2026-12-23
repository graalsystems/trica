// What the list and the map read from the links of the application map.
import type { AppLink, AppNode } from "../api/types";

/** A link with evidence: a relies_on relation is among its relations. */
export const isEvidenced = (l: AppLink): boolean => (l.kinds.relies_on ?? 0) > 0;

export interface LinkCounts {
  declared: number;
  evidenced: number;
}

/** Per application, the links that touch it, in or out. One link may be both. */
export function countLinks(links: readonly AppLink[]): Map<string, LinkCounts> {
  const counts = new Map<string, LinkCounts>();
  for (const l of links) {
    for (const id of [l.from, l.to]) {
      const c = counts.get(id) ?? { declared: 0, evidenced: 0 };
      if (l.declared) c.declared++;
      if (isEvidenced(l)) c.evidenced++;
      counts.set(id, c);
    }
  }
  return counts;
}

export const instanceTotal = (a: AppNode): number => Object.values(a.instances).reduce((n, v) => n + v, 0);

/** The distinct values of an attribute among the applications, sorted. */
export function valuesOf(apps: readonly AppNode[], key: "domain" | "hosting"): string[] {
  return [...new Set(apps.map((a) => a[key] ?? "").filter(Boolean))].sort((a, b) => a.localeCompare(b));
}
