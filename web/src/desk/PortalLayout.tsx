import { useEffect, useRef } from "react";
import { Link, NavLink, Outlet, useLocation, useNavigationType } from "react-router";
import { useDeskUi } from "../auth/useUiConfig";
import { Settings } from "../components/Settings";
import { Icon } from "../components/ui/icons";
import type { Me } from "../api/types";
import { useCan, useMe } from "../hooks";
import { useI18n, type MessageKey } from "../i18n";

/** The pages of the portal, as its header lists them. */
const PAGES: { to: string; label: MessageKey; end?: boolean }[] = [
  { to: "/portal", label: "desk.nav.new", end: true },
  { to: "/portal/tickets", label: "desk.nav.mine" },
  { to: "/portal/approvals", label: "desk.nav.approvals" },
];

const WORK: (typeof PAGES)[number] = { to: "/portal/work", label: "desk.nav.work" };

/** The frame of the portal: a header that wraps on a phone, no sidebar, no inventory search. */
export function PortalLayout() {
  const { t } = useI18n();
  const desk = useDeskUi();
  const read = useCan("read");
  // The work queue is the page of who belongs to a group; the server decides what is in it.
  const me = useMe().data as Me | undefined;
  const works = (me?.desk?.groups.length ?? 0) > 0;
  const pages = works ? [...PAGES, WORK] : PAGES;
  const location = useLocation();
  const navigationType = useNavigationType();
  const mainRef = useRef<HTMLElement>(null);
  const first = useRef(true);
  const lastPath = useRef(location.pathname);

  // As in the console (Layout): focus follows a navigation to the content, but not a
  // replace on the same page.
  useEffect(() => {
    const samePage = navigationType === "REPLACE" && lastPath.current === location.pathname;
    lastPath.current = location.pathname;
    if (first.current) {
      first.current = false;
      return;
    }
    if (!samePage) mainRef.current?.focus();
  }, [location.key, location.pathname, navigationType]);

  // The console is a link from here only where there is one: not on the portal listener.
  const consoleUrl = read && desk ? desk.console_url || (desk.portal_only ? "" : "/") : "";

  return (
    <div className="portal">
      <a href="#main" className="skip-link">
        {t("app.skip")}
      </a>
      <header className="portal-head">
        <Link to="/portal" className="brand">
          <span className="brand-mark" aria-hidden="true">
            <Icon name="inbox" />
          </span>
          <span>{t("desk.name")}</span>
        </Link>
        <nav aria-label={t("nav.main")} className="portal-nav">
          <ul>
            {pages.map((p) => (
              <li key={p.to}>
                <NavLink to={p.to} end={p.end} className="nav-link">
                  {t(p.label)}
                </NavLink>
              </li>
            ))}
            {consoleUrl ? (
              <li>
                <a href={consoleUrl} className="nav-link">
                  {t("desk.nav.console")}
                </a>
              </li>
            ) : null}
          </ul>
        </nav>
        <Settings />
      </header>
      <main id="main" ref={mainRef} tabIndex={-1} className="portal-main">
        <Outlet />
      </main>
    </div>
  );
}
