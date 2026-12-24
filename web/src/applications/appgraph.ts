// The application map as a graph: one node per application, one edge per
// link. A declared link is a solid line with its kind written on it, a link
// that is evidence only a dashed one: never told apart by colour alone. A
// health that is not good is written under the name as well as drawn on the
// border.
import type { Core, ElementDefinition, StylesheetJson } from "cytoscape";
import type { AppLink, AppNode, ApplicationMap } from "../api/types";
import { textWidth } from "../export/vectorPdf";
import { createCytoscape, elkOptions, graphEnv, MAX_FIT_ZOOM, screenPalette, watchTheme, type Palette } from "../topology/graph";

/** A hub is used by more than a third of the other applications, and by this many at least. */
export const HUB_MIN = 4;

/** The applications used by so many others that their lines hide the rest, with how many use each. */
export function hubsOf(map: ApplicationMap): { app: AppNode; users: number }[] {
  const threshold = (map.applications.length - 1) / 3;
  return map.applications
    .map((app) => ({ app, users: new Set(map.links.filter((l) => l.to === app.id).map((l) => l.from)).size }))
    .filter((h) => h.users >= HUB_MIN && h.users > threshold);
}

const FONT = 12;
const PAD = 10;
const LINE = 15;

/**
 * The size of a box, said with the element: ELK lays the graph out before
 * cytoscape has drawn a label, so "as wide as the label" would be nothing yet.
 * The page's font is wider than the Helvetica these widths are of, hence the margin.
 */
export function boxSize(label: string): { w: number; h: number } {
  const lines = label.split("\n");
  return { w: Math.ceil(Math.max(...lines.map((l) => textWidth(l, FONT))) * 1.2) + 2 * PAD, h: lines.length * LINE + 2 * PAD };
}

export interface MapOptions {
  evidence: boolean;
  hubs: boolean;
}

/** What the map draws with these options: the hubs are left out with their lines, unless asked for. */
export function visibleMap(map: ApplicationMap, o: MapOptions): { applications: AppNode[]; links: AppLink[] } {
  const hidden = new Set(o.hubs ? [] : hubsOf(map).map((h) => h.app.id));
  return {
    applications: map.applications.filter((a) => !hidden.has(a.id)),
    links: map.links.filter((l) => (o.evidence || l.declared) && !hidden.has(l.from) && !hidden.has(l.to)),
  };
}

export interface MapText {
  /** The word for a health that is not good. */
  health: (h: string) => string;
  /** The word on a line: the kinds of a declared link, or evidence. */
  link: (l: AppLink) => string;
}

export function toElements(shown: { applications: AppNode[]; links: AppLink[] }, text: MapText): ElementDefinition[] {
  return [
    ...shown.applications.map((a): ElementDefinition => {
      const label = a.health && a.health !== "Healthy" ? `${a.display}\n${text.health(a.health)}` : a.display;
      return { data: { id: a.id, label, health: a.health ?? "", hosting: a.hosting ?? "", ...boxSize(label) } };
    }),
    ...shown.links.map((l): ElementDefinition => ({
      data: { id: `${l.from}>${l.to}`, source: l.from, target: l.to, label: text.link(l) },
      classes: l.declared ? "declared" : "evidence",
    })),
  ];
}

export function appStylesheet(p: Palette): StylesheetJson {
  return [
    {
      selector: "node",
      style: {
        label: "data(label)",
        "font-family": "system-ui, sans-serif",
        "font-size": 12,
        color: p.ink,
        "text-wrap": "wrap",
        "text-valign": "center",
        "text-halign": "center",
        shape: "round-rectangle",
        width: "data(w)",
        height: "data(h)",
        "background-color": p.node,
        "border-width": 1.5,
        "border-color": p.nodeLine,
      },
    },
    { selector: 'node[hosting = "saas"]', style: { shape: "cut-rectangle" } },
    { selector: 'node[health = "Healthy"]', style: { "border-color": p.healthOk } },
    { selector: 'node[health = "Progressing"], node[health = "Suspended"]', style: { "border-color": p.healthWarn, "border-width": 2.5 } },
    { selector: 'node[health = "Degraded"], node[health = "Missing"]', style: { "border-color": p.healthCrit, "border-width": 3 } },
    {
      selector: "edge",
      style: {
        label: "data(label)",
        "font-family": "system-ui, sans-serif",
        "font-size": 10,
        color: p.ink,
        "text-background-color": p.paper,
        "text-background-opacity": 1,
        "text-background-padding": "2px",
        "curve-style": "bezier",
        "target-arrow-shape": "triangle",
        width: 1.5,
      },
    },
    // The application the page is about, on the card of its dependencies.
    { selector: "node.focus", style: { "underlay-color": p.nodeLine, "underlay-opacity": 0.3, "underlay-padding": 8 } },
    { selector: "edge.declared", style: { "line-style": "solid", "line-color": p.declared, "target-arrow-color": p.declared } },
    { selector: "edge.evidence", style: { "line-style": "dashed", "line-dash-pattern": [6, 4], "line-color": p.deduced, "target-arrow-color": p.deduced } },
  ];
}

export interface MapDrawing {
  cy: Core;
  ready: Promise<void>;
  destroy: () => void;
}

export function drawApplications(container: HTMLElement | null, elements: ElementDefinition[], onOpen: (id: string) => void): MapDrawing {
  const doc = container?.ownerDocument;
  const cy = createCytoscape(container, {
    elements,
    style: appStylesheet(screenPalette(doc)),
    layout: { name: "preset" },
    // The table under the map is its keyboard alternative: the canvas takes no focus.
    boxSelectionEnabled: false,
    autoungrabify: true,
    minZoom: 0.1,
    maxZoom: 3,
  });
  cy.on("tap", "node", (e) => onOpen(e.target.id() as string));
  const unwatch = watchTheme(doc, () => void cy.style(appStylesheet(screenPalette(doc))));
  const ready =
    graphEnv.layout === "preset" || cy.nodes().length === 0
      ? Promise.resolve()
      : new Promise<void>((resolve, reject) => {
          const layout = cy.layout(elkOptions(cy.nodes().length) as Parameters<Core["layout"]>[0]);
          layout.one("layoutstop", () => {
            if (cy.zoom() > MAX_FIT_ZOOM) {
              cy.zoom(MAX_FIT_ZOOM);
              cy.center();
            }
            resolve();
          });
          try {
            layout.run();
          } catch (err) {
            reject(err instanceof Error ? err : new Error(String(err)));
          }
        });
  return {
    cy,
    ready,
    destroy: () => {
      unwatch();
      cy.destroy();
    },
  };
}

/** How many pairs of boxes lie on one another: a layout that leaves none can be read. */
export function overlaps(cy: Core): number {
  const boxes = cy.nodes().map((n) => ({ ...n.position(), w: Number(n.data("w")), h: Number(n.data("h")) }));
  let count = 0;
  boxes.forEach((a, i) => {
    for (const b of boxes.slice(i + 1)) if (Math.abs(a.x - b.x) * 2 < a.w + b.w && Math.abs(a.y - b.y) * 2 < a.h + b.h) count++;
  });
  return count;
}
