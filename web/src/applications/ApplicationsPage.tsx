// The Applications page: every application the caller reads, with what is
// known of its links (ADR 0077). The filters are in the address, so a review
// ("evidence without declaration") can be sent to someone.
import { useQuery } from "@tanstack/react-query";
import { type FormEvent } from "react";
import { useSearchParams } from "react-router";
import { api } from "../api/endpoints";
import type { AppLink, AppNode, ApplicationMap, QueryOf } from "../api/types";
import { Async } from "../components/Async";
import { ObjectLink } from "../components/ObjectLink";
import { Table } from "../components/ui";
import { useI18n, type MessageKey } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { AppHealth } from "./AppHealth";
import { countLinks, instanceTotal, valuesOf } from "./links";

type LinkFilter = NonNullable<QueryOf<"/applications/map">["filter"]>;
const LINK_FILTERS: LinkFilter[] = ["undeclared", "unevidenced"];
const HOSTINGS = new Set(["self", "saas"]);
const CRITICALITIES = new Set(["low", "medium", "high", "critical"]);

export function ApplicationsPage() {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const filter = LINK_FILTERS.find((f) => f === params.get("filter"));
  const domain = params.get("domain") ?? "";
  const hosting = params.get("hosting") ?? "";
  usePageTitle(t("applications.title"));

  const query = useQuery({
    queryKey: ["application-map", filter ?? ""],
    queryFn: ({ signal }) => api.applicationMap(filter ? { filter } : {}, signal),
  });

  const apply = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const next = new URLSearchParams(params);
    for (const key of ["filter", "domain", "hosting"]) {
      const v = form.get(key);
      if (typeof v === "string" && v) next.set(key, v);
      else next.delete(key);
    }
    setParams(next);
  };

  return (
    <>
      <h1>{t("applications.title")}</h1>
      <p>{t("applications.intro")}</p>
      <Async query={query}>
        {(map) => (
          <>
            {/* The key brings the fields back in step with the address (Back, a link). */}
            <form className="filters" aria-label={t("applications.filters")} onSubmit={apply} key={params.toString()}>
              <label>
                {t("applications.filter.links")}
                <select name="filter" defaultValue={filter ?? ""}>
                  <option value="">{t("filter.all")}</option>
                  {LINK_FILTERS.map((f) => (
                    <option key={f} value={f}>
                      {t(`applications.filter.${f}`)}
                    </option>
                  ))}
                </select>
              </label>
              <Choice name="domain" label={t("applications.filter.domain")} value={domain} values={valuesOf(map.applications, "domain")} />
              <Choice
                name="hosting"
                label={t("applications.filter.hosting")}
                value={hosting}
                values={valuesOf(map.applications, "hosting")}
                text={(v) => (HOSTINGS.has(v) ? t(`hosting.${v}` as MessageKey) : v)}
              />
              <button type="submit">{t("filter.apply")}</button>
            </form>
            <List map={map} filter={filter} domain={domain} hosting={hosting} />
          </>
        )}
      </Async>
    </>
  );
}

function Choice({ name, label, value, values, text = (v) => v }: { name: string; label: string; value: string; values: string[]; text?: (v: string) => string }) {
  const { t } = useI18n();
  // A value the answer no longer holds stays selectable: the address says it.
  const all = value && !values.includes(value) ? [...values, value] : values;
  return (
    <label>
      {label}
      <select name={name} defaultValue={value}>
        <option value="">{t("filter.all")}</option>
        {all.map((v) => (
          <option key={v} value={v}>
            {text(v)}
          </option>
        ))}
      </select>
    </label>
  );
}

function List({ map, filter, domain, hosting }: { map: ApplicationMap; filter?: LinkFilter; domain: string; hosting: string }) {
  const { t, tp } = useI18n();
  const counts = countLinks(map.links);
  const names = new Map(map.applications.map((a) => [a.id, a.display]));
  const rows = map.applications.filter(
    (a) => (!filter || counts.has(a.id)) && (!domain || a.domain === domain) && (!hosting || a.hosting === hosting),
  );
  return (
    <>
      {filter ? <p className="hint">{t("applications.filtered")}</p> : null}
      {rows.length === 0 ? (
        <p>{t(map.applications.length === 0 ? "applications.empty" : "applications.emptyFiltered")}</p>
      ) : (
        <>
          <p role="status">{tp("applications.count", rows.length)}</p>
          <Table>
            <caption className="sr-only">{t("applications.title")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("applications.name")}</th>
                <th scope="col">{t("applications.owner")}</th>
                <th scope="col">{t("applications.instances")}</th>
                <th scope="col">{t("applications.health")}</th>
                <th scope="col">{t("applications.declared")}</th>
                <th scope="col">{t("applications.evidenced")}</th>
                {filter ? <th scope="col">{t("applications.matching")}</th> : null}
              </tr>
            </thead>
            <tbody>
              {rows.map((a) => (
                <tr key={a.id} data-application={a.name}>
                  <th scope="row" data-label={t("applications.name")}>
                    <ObjectLink id={a.id} display={a.display} />
                    <About app={a} />
                  </th>
                  <td data-label={t("applications.owner")}>{a.owner || <span className="muted">—</span>}</td>
                  <td data-label={t("applications.instances")}>
                    <Instances app={a} />
                  </td>
                  <td data-label={t("applications.health")}>
                    <AppHealth value={a.health} />
                  </td>
                  <td data-label={t("applications.declared")}>{counts.get(a.id)?.declared ?? 0}</td>
                  <td data-label={t("applications.evidenced")}>{counts.get(a.id)?.evidenced ?? 0}</td>
                  {filter ? (
                    <td data-label={t("applications.matching")}>
                      <Matching app={a.id} links={map.links} names={names} />
                    </td>
                  ) : null}
                </tr>
              ))}
            </tbody>
          </Table>
        </>
      )}
      {map.notes.unresolved > 0 ? <p className="hint">{tp("applications.unresolved", map.notes.unresolved)}</p> : null}
    </>
  );
}

/** Domain, criticality and hosting, under the name. */
function About({ app }: { app: AppNode }) {
  const { t } = useI18n();
  const parts = [
    app.domain,
    app.criticality && CRITICALITIES.has(app.criticality) ? t(`criticality.${app.criticality}` as MessageKey) : app.criticality,
    app.hosting && HOSTINGS.has(app.hosting) ? t(`hosting.${app.hosting}` as MessageKey) : app.hosting,
  ].filter(Boolean);
  return parts.length ? <div className="muted app-about">{parts.join(" · ")}</div> : null;
}

function Instances({ app }: { app: AppNode }) {
  const { t, number } = useI18n();
  const total = instanceTotal(app);
  const perEnv = Object.entries(app.instances).sort(([a], [b]) => a.localeCompare(b));
  return (
    <>
      {number(total)}
      {total > 0 ? <div className="muted app-about">{perEnv.map(([env, n]) => `${env || t("applications.noEnvironment")} ${number(n)}`).join(", ")}</div> : null}
    </>
  );
}

function Matching({ app, links, names }: { app: string; links: AppLink[]; names: Map<string, string> }) {
  const { t } = useI18n();
  return (
    <ul className="app-links">
      {links
        .filter((l) => l.from === app || l.to === app)
        .map((l) => {
          const other = l.from === app ? l.to : l.from;
          const name = names.get(other) ?? other;
          return <li key={`${l.from}>${l.to}`}>{t(l.from === app ? "applications.uses" : "applications.usedBy", { name })}</li>;
        })}
    </ul>
  );
}
