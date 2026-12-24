import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { Async } from "../components/Async";
import { EmptyState } from "../components/ui/EmptyState";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi } from "./api";
import { useText } from "./text";

/** What the caller may ask for. */
export function CataloguePage() {
  const { t } = useI18n();
  const text = useText();
  usePageTitle(t("desk.nav.new"));
  const catalogue = useQuery({ queryKey: ["desk", "types"], queryFn: ({ signal }) => deskApi.types(signal) });
  return (
    <>
      <h1>{t("desk.nav.new")}</h1>
      <Async query={catalogue}>
        {({ types }) =>
          types.length === 0 ? (
            <EmptyState>{t("desk.catalogue.empty")}</EmptyState>
          ) : (
            <ul className="portal-types">
              {types.map((type) => (
                <li key={type.key} className="card">
                  <h2 id={`type-${type.key}`}>
                    <Link to={`/portal/new/${encodeURIComponent(type.key)}`} className="portal-type-link">
                      {text(type.title, type.key)}
                    </Link>
                  </h2>
                  {text(type.description) ? <p>{text(type.description)}</p> : null}
                  {type.may_file ? null : <p className="hint">{t("desk.catalogue.othersOnly")}</p>}
                </li>
              ))}
            </ul>
          )
        }
      </Async>
    </>
  );
}
