import { Link } from "react-router";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";

export function PortalNotFoundPage() {
  const { t } = useI18n();
  usePageTitle(t("notFound.title"));
  return (
    <>
      <h1>{t("notFound.title")}</h1>
      <p>
        <Link to="/portal">{t("desk.back")}</Link>
      </p>
    </>
  );
}
