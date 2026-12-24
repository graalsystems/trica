// The Dependencies card of an application's page: what it uses, what needs it
// (GET /applications/map centred on it, ADR 0077), and what goes down with it
// (GET /impact, ADR 0011).
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense } from "react";
import { ApiError } from "../api/client";
import { api } from "../api/endpoints";
import type { AppLink, AppMember, ApplicationMap, ImpactView, ObjectView } from "../api/types";
import { Confidence } from "../components/Badge";
import { Async, Loading } from "../components/Async";
import { ObjectLink } from "../components/ObjectLink";
import { Card, Pill, Table } from "../components/ui";
import { useI18n, type MessageKey } from "../i18n";

const DependencyGraph = lazy(() => import("../applications/DependencyGraph").then((m) => ({ default: m.DependencyGraph })));

const LEVELS = new Set(["high", "medium", "low"]);
const EVIDENCE = new Set(["argocd_application", "argocd_resource", "registry", "storage", "ingress", "network_policy", "fqdn_policy"]);
const IMPACT_LIMIT = 50;

export function AppDependencies({ app }: { app: ObjectView }) {
  const { t, tp } = useI18n();
  const map = useQuery({
    queryKey: ["application-map", "focus", app.id],
    queryFn: ({ signal }) => api.applicationMap({ id: app.id, evidence: true }, signal),
  });
  return (
    <Card title={t("dependencies.title")} titleId="dependencies-h" className="dependencies">
      <Async query={map}>
        {(m) =>
          m.links.length === 0 ? (
            <p className="hint">{t("dependencies.empty")}</p>
          ) : (
            <>
              <Suspense fallback={<Loading />}>
                <DependencyGraph map={m} focus={app.id} label={t("dependencies.figure", { name: app.display, links: tp("appmap.links", m.links.length) })} />
              </Suspense>
              <Direction map={m} focus={app.id} out />
              <Direction map={m} focus={app.id} out={false} />
            </>
          )
        }
      </Async>
      <Impact app={app} />
    </Card>
  );
}

/** One side of the application: what it uses (out), or what uses it. Declared links first, then the evidence. */
function Direction({ map, focus, out }: { map: ApplicationMap; focus: string; out: boolean }) {
  const { t } = useI18n();
  const title = t(out ? "dependencies.dependsOn" : "dependencies.neededBy");
  const names = new Map(map.applications.map((a) => [a.id, a.display]));
  const links = map.links.filter((l) => (out ? l.from : l.to) === focus);
  const row = (l: AppLink) => {
    const other = out ? l.to : l.from;
    return <Row key={other} link={l} id={other} name={names.get(other)} />;
  };
  const declared = links.filter((l) => l.declared);
  const evidence = links.filter((l) => !l.declared);
  return (
    <>
      <h3>{title}</h3>
      {links.length === 0 ? (
        <p className="hint">{t(out ? "dependencies.noneDependsOn" : "dependencies.noneNeededBy")}</p>
      ) : (
        <Table>
          <caption className="sr-only">{title}</caption>
          <thead>
            <tr>
              <th scope="col">{t("dependencies.application")}</th>
              <th scope="col">{t("dependencies.link")}</th>
              <th scope="col">{t("dependencies.proof")}</th>
              <th scope="col">{t("dependencies.relations")}</th>
            </tr>
          </thead>
          {declared.length > 0 ? <tbody>{declared.map(row)}</tbody> : null}
          {evidence.length > 0 ? (
            <tbody>
              <tr>
                <th scope="colgroup" colSpan={4} className="muted">
                  {t("dependencies.evidenceHeading")}
                </th>
              </tr>
              {evidence.map(row)}
            </tbody>
          ) : null}
        </Table>
      )}
    </>
  );
}

function Row({ link, id, name }: { link: AppLink; id: string; name?: string }) {
  const { t, number } = useI18n();
  const kinds = Object.entries(link.evidence).sort(([a], [b]) => a.localeCompare(b));
  const kindText = (k: string) => (EVIDENCE.has(k) ? t(`dependencies.kindOfEvidence.${k}` as MessageKey) : k);
  const level = link.level && LEVELS.has(link.level) ? t(`dependencies.level.${link.level}` as MessageKey) : link.level;
  return (
    <tr data-declared={link.declared}>
      <th scope="row" data-label={t("dependencies.application")}>
        <ObjectLink id={id} display={name} />
      </th>
      <td data-label={t("dependencies.link")}>
        <Pill tone={link.declared ? "declared" : "neutral"}>{t(link.declared ? "dependencies.movesImpact" : "dependencies.evidenceOnly")}</Pill>{" "}
        <span className="muted">
          {Object.keys(link.kinds)
            .filter((k) => k !== "relies_on")
            .sort()
            .map((k) => t(`appmap.kind.${k}` as MessageKey))
            .join(", ")}
        </span>
      </td>
      <td data-label={t("dependencies.proof")}>
        {kinds.length === 0 ? (
          <span className="muted">{t("dependencies.noEvidence")}</span>
        ) : (
          <>
            {kinds.map(([k, n]) => `${kindText(k)} (${number(n)})`).join(", ")}
            {level ? <div className="muted app-about">{level}</div> : null}
          </>
        )}
      </td>
      <td data-label={t("dependencies.relations")}>
        <Members link={link} />
      </td>
    </tr>
  );
}

const reasonsOf = (m: AppMember): string[] => {
  const r = m.attributes?.reasons;
  return Array.isArray(r) ? r.filter((v): v is string => typeof v === "string") : [];
};

function Members({ link }: { link: AppLink }) {
  const { t, tp } = useI18n();
  const members = link.members ?? [];
  const more = (link.members_total ?? members.length) - members.length;
  return (
    <details>
      <summary>{tp("dependencies.show", link.members_total ?? members.length)}</summary>
      <ul className="app-links">
        {members.map((m) => (
          <li key={`${m.type} ${m.from.id} ${m.to.id}`}>
            <ObjectLink id={m.from.id} display={m.from.display} /> {t(m.type === "relies_on" ? "dependencies.reliesOn" : (`appmap.kind.${m.type}` as MessageKey))} <ObjectLink id={m.to.id} display={m.to.display} />
            <div className="muted app-about">
              {reasonsOf(m).map((r) => (
                <div key={r}>{r}</div>
              ))}
              {t("dependencies.source", { source: m.source })} <Confidence value={m.confidence} />
            </div>
          </li>
        ))}
      </ul>
      {more > 0 ? <p className="hint">{tp("dependencies.more", more)}</p> : null}
    </details>
  );
}

function Impact({ app }: { app: ObjectView }) {
  const { t } = useI18n();
  const impact = useQuery({
    queryKey: ["impact", app.id],
    queryFn: ({ signal }) => api.impact({ objects: app.id, types: "application", limit: IMPACT_LIMIT }, signal),
  });
  return (
    <>
      <h3>{t("dependencies.impact")}</h3>
      {impact.isError && impact.error instanceof ApiError && impact.error.status === 404 ? (
        <p className="hint">{t("dependencies.impactUnknown")}</p>
      ) : (
        <Async query={impact}>{(v) => <Affected impact={v} />}</Async>
      )}
    </>
  );
}

function Affected({ impact }: { impact: ImpactView }) {
  const { t, tp } = useI18n();
  const down = impact.down_by_type.application ?? 0;
  const degraded = impact.degraded_by_type.application ?? 0;
  if (down + degraded === 0) return <p>{t("dependencies.impactNone")}</p>;
  return (
    <>
      {down > 0 ? <p>{tp("dependencies.impactDown", down)}</p> : null}
      {degraded > 0 ? <p>{tp("dependencies.impactDegraded", degraded)}</p> : null}
      <ul className="app-links" aria-label={t("dependencies.impact")}>
        {impact.items.map((a) => (
          <li key={a.id}>
            <ObjectLink id={a.id} display={a.display} /> {t(a.state === "down" ? "dependencies.state.down" : "dependencies.state.degraded")}
          </li>
        ))}
      </ul>
      {impact.total > impact.items.length ? <p className="hint">{t("dependencies.truncated", { count: impact.items.length })}</p> : null}
    </>
  );
}
