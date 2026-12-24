import { clearToken } from "../api/token";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";

/** Signed in, and nothing may be done: said once, with a way to sign in as someone else. */
export function NoRightsPage() {
  const { t } = useI18n();
  usePageTitle(t("desk.noRights.title"));
  return (
    <main id="main" className="login">
      <h1>{t("desk.noRights.title")}</h1>
      <p>{t("desk.noRights.body")}</p>
      <button type="button" onClick={clearToken}>
        {t("settings.signOut")}
      </button>
    </main>
  );
}
