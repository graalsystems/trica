import { useContext } from "react";
import { Navigate } from "react-router";
import { clearToken } from "../api/token";
import { UiConfigContext } from "../auth/useUiConfig";
import { Loading } from "../components/Async";
import { Layout } from "../components/Layout";
import { useCan } from "../hooks";
import { useI18n } from "../i18n";

/**
 * What a signed-in caller gets at an address of the console. On the portal listener there is
 * no console, so it is the portal; a caller who may not read the inventory but may use the
 * service desk is taken to the portal too; anyone else is told once that they have no access.
 */
export function ConsoleFace() {
  const ui = useContext(UiConfigContext);
  const read = useCan("read");
  const deskUser = useCan("desk.use");
  // Until the settings are known there is no telling whether this address has a console.
  if (!ui) return <Loading />;
  const desk = ui.desk;
  if (desk?.portal_only) return <Navigate to="/portal" replace />;
  if (read) return <Layout />;
  if (desk && deskUser) return <Navigate to="/portal" replace />;
  return <NoAccess />;
}

function NoAccess() {
  const { t } = useI18n();
  return (
    <main id="main">
      <div role="alert" className="notice notice-error">
        <h1>{t("noAccess.title")}</h1>
        <p>{t("noAccess.body")}</p>
        <button type="button" onClick={clearToken}>
          {t("settings.signOut")}
        </button>
      </div>
    </main>
  );
}
