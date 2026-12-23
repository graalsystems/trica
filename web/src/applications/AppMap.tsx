// The Map tab of the Applications page: the applications and their links as a
// graph, its legend, and the same links as a table (the canvas is a picture).
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router";
import type { AppLink, ApplicationMap } from "../api/types";
import { ObjectLink } from "../components/ObjectLink";
import { Table } from "../components/ui";
import { useI18n, type MessageKey } from "../i18n";
import { drawApplications, hubsOf, overlaps, toElements, visibleMap } from "./appgraph";

const KINDS = new Set(["depends_on", "calls", "relies_on"]);

export function AppMap({ map, evidenceOnly }: { map: ApplicationMap; evidenceOnly: boolean }) {
  const { t, tp } = useI18n();
  const navigate = useNavigate();
  // Under "evidence without declaration" there is nothing else to draw.
  const [asked, setEvidence] = useState(false);
  const evidence = asked || evidenceOnly;
  const [hubs, setHubs] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  const found = useMemo(() => hubsOf(map), [map]);
  const shown = useMemo(() => visibleMap(map, { evidence, hubs }), [map, evidence, hubs]);
  const names = new Map(map.applications.map((a) => [a.id, a.display]));

  const kindText = (k: string) => (KINDS.has(k) ? t(`appmap.kind.${k}` as MessageKey) : k);
  // A declared link says its declared kinds, not the evidence that confirms it.
  const linkText = (l: AppLink) =>
    l.declared
      ? Object.keys(l.kinds)
          .filter((k) => k !== "relies_on")
          .sort()
          .map(kindText)
          .join(", ")
      : kindText("relies_on");
  const healthText = (h: string) => t(`appHealth.${h}` as MessageKey);

  const elements = useMemo(
    () => toElements(shown, { health: healthText, link: linkText }),
    // The words change with the language only, which t follows.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [shown, t],
  );

  const [outcome, setOutcome] = useState<{ of: object; kind: "ready" | "failed"; detail?: string; overlaps?: number } | null>(null);
  const state = outcome?.of === elements ? outcome : { kind: "layout" as const, detail: undefined, overlaps: undefined };

  useEffect(() => {
    const d = drawApplications(box.current, elements, (id) => void navigate(`/objects/${encodeURIComponent(id)}`));
    let live = true;
    d.ready.then(
      () => live && setOutcome({ of: elements, kind: "ready", overlaps: overlaps(d.cy) }),
      (e: unknown) => live && setOutcome({ of: elements, kind: "failed", detail: e instanceof Error ? e.message : String(e) }),
    );
    return () => {
      live = false;
      d.destroy();
    };
  }, [elements, navigate]);

  return (
    <>
      <fieldset className="appmap-options">
        <legend className="sr-only">{t("appmap.options")}</legend>
        <label>
          <input type="checkbox" checked={evidence} disabled={evidenceOnly} onChange={(e) => setEvidence(e.target.checked)} /> {t("appmap.evidence")}
        </label>
        {found.length > 0 ? (
          <label>
            <input type="checkbox" checked={hubs} onChange={(e) => setHubs(e.target.checked)} /> {t("appmap.hubs")}
          </label>
        ) : null}
      </fieldset>
      <ul className="topology-legend" aria-label={t("appmap.legend")}>
        <li>
          <svg width="32" height="8" aria-hidden="true">
            <line x1="0" y1="4" x2="32" y2="4" className="legend-line-declared" strokeWidth="2" />
          </svg>
          {t("appmap.legend.declared")}
        </li>
        <li>
          <svg width="32" height="8" aria-hidden="true">
            <line x1="0" y1="4" x2="32" y2="4" className="appmap-legend-evidence" strokeWidth="2" />
          </svg>
          {t("appmap.legend.evidence")}
        </li>
        <li>{t("appmap.legend.health")}</li>
        <li>{t("appmap.legend.saas")}</li>
      </ul>
      {state.kind === "layout" ? (
        <p role="status" className="loading">
          {t("appmap.layouting")}
        </p>
      ) : null}
      {state.kind === "failed" ? (
        <p role="alert" className="notice notice-error">
          {t("appmap.layoutFailed", { detail: state.detail ?? "" })}
        </p>
      ) : null}
      <div
        ref={box}
        className="appmap-canvas"
        role="img"
        aria-label={t("appmap.figure", { applications: tp("applications.count", shown.applications.length), links: tp("appmap.links", shown.links.length) })}
        data-state={state.kind}
        data-nodes={shown.applications.length}
        data-edges={shown.links.length}
        data-overlaps={state.overlaps}
      />
      {!hubs && found.length > 0 ? (
        <section aria-labelledby="hubs-h">
          <h2 id="hubs-h">{t("appmap.hubList")}</h2>
          <ul>
            {found.map((h) => (
              <li key={h.app.id}>
                <ObjectLink id={h.app.id} display={h.app.display} /> ({tp("appmap.hubUsedBy", h.users)})
              </li>
            ))}
          </ul>
        </section>
      ) : null}
      <h2>{t("appmap.table")}</h2>
      {shown.links.length === 0 ? (
        <p>{t("appmap.noLinks")}</p>
      ) : (
        <Table>
          <caption className="sr-only">{t("appmap.table")}</caption>
          <thead>
            <tr>
              <th scope="col">{t("appmap.from")}</th>
              <th scope="col">{t("appmap.to")}</th>
              <th scope="col">{t("appmap.nature")}</th>
            </tr>
          </thead>
          <tbody>
            {shown.links.map((l) => (
              <tr key={`${l.from}>${l.to}`}>
                <th scope="row" data-label={t("appmap.from")}>
                  <ObjectLink id={l.from} display={names.get(l.from)} />
                </th>
                <td data-label={t("appmap.to")}>
                  <ObjectLink id={l.to} display={names.get(l.to)} />
                </td>
                <td data-label={t("appmap.nature")}>{linkText(l)}</td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </>
  );
}
