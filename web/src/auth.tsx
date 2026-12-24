import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore, type ReactNode } from "react";
import { useLocation } from "react-router";
import { CALLBACK_PATH } from "./auth/oidc";
import { UiConfigContext, useUiConfig } from "./auth/useUiConfig";
import { getAuthState, subscribeAuth } from "./api/token";
import { startRenewal } from "./auth/renew";
import { ErrorBox, Loading } from "./components/Async";
import { useMe } from "./hooks";
import { isPortalPath } from "./desk/paths";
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
    const portal = ui?.desk?.portal_only === true || isPortalPath(pathname);
    // Whether there is a form to paste a token into depends on the settings: wait for them.
    if (portal && !ui) return <Loading />;
    return <LoginPage rejected={auth.rejected} sso={ui?.oidc ?? null} portal={portal} />;
  }
  return (
    <UiConfigContext value={ui}>
      <Authenticated>{children}</Authenticated>
    </UiConfigContext>
  );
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
  return <>{children}</>;
}
