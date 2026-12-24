// The graph of one application and its neighbours, on its page. A lazy chunk:
// the page opens without the graph engine.
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router";
import type { ApplicationMap } from "../api/types";
import { useI18n, type MessageKey } from "../i18n";
import { drawApplications, toElements } from "./appgraph";
import { linkText } from "./links";

export function DependencyGraph({ map, focus, label }: { map: ApplicationMap; focus: string; label: string }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const box = useRef<HTMLDivElement>(null);
  const [ready, setReady] = useState<object | null>(null);
  const [failed, setFailed] = useState<{ of: object; detail: string } | null>(null);
  const elements = useMemo(
    () =>
      toElements(map, {
        health: (h) => t(`appHealth.${h}` as MessageKey),
        link: (l) => linkText(l, t),
      }),
    [map, t],
  );

  useEffect(() => {
    const d = drawApplications(box.current, elements, (id) => {
      if (id !== focus) void navigate(`/objects/${encodeURIComponent(id)}`);
    });
    d.cy.getElementById(focus).addClass("focus");
    let live = true;
    d.ready.then(
      () => live && setReady(elements),
      (e: unknown) => live && setFailed({ of: elements, detail: e instanceof Error ? e.message : String(e) }),
    );
    return () => {
      live = false;
      d.destroy();
    };
  }, [elements, focus, navigate]);

  return (
    <>
      {failed?.of === elements ? (
        <p role="alert" className="notice notice-error">
          {t("appmap.layoutFailed", { detail: failed.detail })}
        </p>
      ) : null}
      <div
        ref={box}
        className="appmap-canvas appmap-canvas-card"
        role="img"
        aria-label={label}
        data-state={ready === elements ? "ready" : "layout"}
        data-nodes={map.applications.length}
        data-edges={map.links.length}
      />
    </>
  );
}
