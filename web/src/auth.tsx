import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore, type ReactNode } from "react";
import { useLocation } from "react-router";
import { CALLBACK_PATH } from "./auth/oidc";
import { useUiConfig } from "./auth/useUiConfig";
import { clearToken, getAuthState, subscribeAuth } from "./api/token";
import { startRenewal } from "./auth/renew";
import { ErrorBox, Loading } from "./components/Async";
import { useMe } from "./hooks";
import { useI18n } from "./i18n";
import { LoginPage } from "./pages/LoginPage";
import { OidcCallbackPage } from "./pages/OidcCallbackPage";

/**
 * Shows the sign-in form until there is a token, then loads who the caller is
 * (GET /me) before showing the app, so that the first render already knows
 * which actions to offer. A 401 anywhere clears the token (see api/client) and
 * lands back here.
 */
export function AuthGate({ children }: { children: ReactNode }) {
  const auth = useSyncExternalStore(subscribeAuth, getAuthState);
  const client = useQueryClient();
  const ui = useUiConfig();
  const { pathname } = useLocation();

  // A single sign-on session renews its token before it expires.
  useEffect(() => startRenewal(), []);

  // Nothing cached for one caller may be shown to the next.
  useEffect(() => {
    if (!auth.token) client.clear();
  }, [auth.token, client]);

  if (!auth.token) {
    if (pathname === CALLBACK_PATH) return ui ? <OidcCallbackPage cfg={ui.oidc} /> : <Loading />;
    return <LoginPage rejected={auth.rejected} sso={ui?.oidc ?? null} />;
  }
  return <Authenticated>{children}</Authenticated>;
}

function Authenticated({ children }: { children: ReactNode }) {
  const me = useMe();
  if (me.isPending)
    return (
      <main id="main">
        <Loading />
      </main>
    );
  if (me.isError)
    return (
      <main id="main">
        <ErrorBox error={me.error} onRetry={() => void me.refetch()} />
      </main>
    );
  // GET /me answers any signed-in caller: one without the read action would
  // only meet refusals in the console, so it is told once, here.
  if (!me.data.actions.includes("read")) return <NoAccess />;
  return <>{children}</>;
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
