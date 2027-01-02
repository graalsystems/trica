import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import { Async } from "../components/Async";
import { EmptyState } from "../components/ui/EmptyState";
import { CategoryIcon } from "./categoryIcons";
import { useI18n, type MessageKey } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi, type Catalogue, type TypeRef } from "./api";
import { group, matches, words } from "./catalogue";
import { Going } from "./CatalogueGoing";
import { useText } from "./text";

/** Whether a key press is meant for a field: typing a "/" there is typing. */
function typingInto(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName));
}

/** The home of the portal: what the caller may ask for, searchable and under categories, and what is going on. */
export function CataloguePage() {
  const { t } = useI18n();
  usePageTitle(t("desk.nav.new"));
  const catalogue = useQuery({ queryKey: ["desk", "types"], queryFn: ({ signal }) => deskApi.types(signal) });
  return (
    <>
      <h1>{t("desk.nav.new")}</h1>
      <Async query={catalogue}>
        {(c) => (c.types.length === 0 ? <EmptyState>{t("desk.catalogue.empty")}</EmptyState> : <Home catalogue={c} />)}
      </Async>
    </>
  );
}

function Home({ catalogue }: { catalogue: Catalogue }) {
  // An answer without `categories` is a file without categories.
  const declared = useMemo(() => catalogue.categories ?? [], [catalogue.categories]);
  const { t, tp } = useI18n();
  const text = useText();
  const [query, setQuery] = useState("");
  const field = useRef<HTMLInputElement>(null);

  // "/" puts the cursor in the search, from anywhere that is not a field: on demand, never on load.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || typingInto(e.target)) return;
      e.preventDefault();
      field.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  const found = useMemo(() => {
    const needles = words(query);
    const byKey = new Map(declared.map((c) => [c.key, c]));
    return catalogue.types.filter((type) => matches(type, type.category ? byKey.get(type.category) : undefined, needles));
  }, [catalogue.types, declared, query]);
  const groups = useMemo(() => group(found, declared), [found, declared]);
  const general = query.trim() === "" ? undefined : catalogue.types.find((type) => type.general && type.may_file);
  const titled = declared.length > 0;

  return (
    <>
      <div className="portal-search">
        <label htmlFor="portal-search">{t("desk.catalogue.search.label")}</label>
        <input
          id="portal-search"
          ref={field}
          type="search"
          autoComplete="off"
          value={query}
          aria-describedby="portal-search-hint"
          onChange={(e) => setQuery(e.target.value)}
        />
        <p id="portal-search-hint" className="hint">
          {t("desk.catalogue.search.hint")}
        </p>
        <p role="status" className="sr-only">
          {found.length === 0 ? t("desk.catalogue.found.none") : tp("desk.catalogue.found", found.length)}
        </p>
      </div>
      {query.trim() === "" ? <Going /> : null}
      {found.length === 0 ? (
        <EmptyState icon="search">
          {t("desk.catalogue.noMatch", { query: query.trim() })}
          {general ? (
            <>
              {" "}
              {t("desk.catalogue.general")} <Link to={newPath(general)}>{text(general.title, general.key)}</Link>
            </>
          ) : null}
        </EmptyState>
      ) : (
        groups.map((g) => {
          const id = `category-${g.key || "other"}`;
          const title = g.category ? text(g.category.title, g.category.key) : titled ? t("desk.catalogue.rest") : t("desk.catalogue.types");
          const hidden = !g.category && !titled;
          return (
            <section key={g.key} className="portal-group" aria-labelledby={id}>
              <div className={hidden ? "sr-only" : "portal-group-head"}>
                {g.category ? <CategoryIcon name={g.category.icon} /> : null}
                <h2 id={id}>{title}</h2>
              </div>
              {g.category && text(g.category.description) ? <p className="hint">{text(g.category.description)}</p> : null}
              <ul className="portal-types">
                {g.types.map((type) => (
                  <TypeCard key={type.key} type={type} />
                ))}
              </ul>
            </section>
          );
        })
      )}
    </>
  );
}

const newPath = (type: TypeRef) => `/portal/new/${encodeURIComponent(type.key)}`;

/** A request type: what it is for and whether it is a request or an incident. The one link stretches over the whole card. */
function TypeCard({ type }: { type: TypeRef }) {
  const { t } = useI18n();
  const text = useText();
  const kind = type.kind === "incident" ? "incident" : "request";
  return (
    <li className="card">
      <h3>
        <Link to={newPath(type)} className="portal-type-link">
          {text(type.title, type.key)}
        </Link>
      </h3>
      {text(type.description) ? <p>{text(type.description)}</p> : null}
      <p className="hint portal-type-kind">{t(`desk.catalogue.kind.${kind}` as MessageKey)}</p>
      {type.may_file ? null : <p className="hint">{t("desk.catalogue.othersOnly")}</p>}
    </li>
  );
}
