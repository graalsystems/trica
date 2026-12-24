import { useQuery } from "@tanstack/react-query";
import { useLocation } from "react-router";
import { Async } from "../components/Async";
import { Pager, PAGE_SIZE, useOffset } from "../components/Pager";
import { Time } from "../components/Time";
import { ButtonLink } from "../components/ui/Button";
import { EmptyState } from "../components/ui/EmptyState";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi } from "./api";
import { TicketState } from "./StatePill";

/** The tickets the caller asked for or filed, newest first. */
export function TicketsPage() {
  const { t } = useI18n();
  usePageTitle(t("desk.nav.mine"));
  const offset = useOffset();
  // Set by the form that has just filed.
  const filed = (useLocation().state as { filed?: string } | null)?.filed;
  const tickets = useQuery({
    queryKey: ["desk", "tickets", offset],
    queryFn: ({ signal }) => deskApi.tickets({ limit: PAGE_SIZE, offset }, signal),
  });
  return (
    <>
      <h1>{t("desk.nav.mine")}</h1>
      {filed ? (
        <p role="status" className="notice">
          {t("desk.tickets.filed", { key: filed })}
        </p>
      ) : null}
      <Async query={tickets}>
        {(page) =>
          page.total === 0 ? (
            <EmptyState action={<ButtonLink to="/portal">{t("desk.nav.new")}</ButtonLink>}>{t("desk.tickets.empty")}</EmptyState>
          ) : (
            <>
              <ul className="portal-tickets">
                {page.items.map((ticket) => (
                  <li key={ticket.id} className="card">
                    <div className="portal-ticket-head">
                      <span className="mono">{ticket.key}</span>
                      <TicketState state={ticket.state} />
                    </div>
                    <p className="portal-ticket-title">{ticket.title}</p>
                    <p className="hint">
                      {t("desk.tickets.updated")} <Time iso={ticket.updated_at} />
                    </p>
                  </li>
                ))}
              </ul>
              <Pager total={page.total} limit={page.limit} offset={page.offset} />
            </>
          )
        }
      </Async>
    </>
  );
}
