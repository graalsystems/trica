import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { Async } from "../components/Async";
import { Time } from "../components/Time";
import { EmptyState } from "../components/ui/EmptyState";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi } from "./api";
import { useGroup, useMoney, useText } from "./text";

/** What waits for the caller's decision, oldest first. The decision is taken on the ticket. */
export function ApprovalsPage() {
  const { t } = useI18n();
  const money = useMoney();
  const text = useText();
  const group = useGroup();
  usePageTitle(t("desk.nav.approvals"));
  const inbox = useQuery({ queryKey: ["desk", "approvals"], queryFn: ({ signal }) => deskApi.approvals(signal) });
  return (
    <>
      <h1>{t("desk.nav.approvals")}</h1>
      <Async query={inbox}>
        {({ items }) =>
          items.length === 0 ? (
            <EmptyState>{t("desk.approvals.empty")}</EmptyState>
          ) : (
            <ul className="portal-tickets">
              {items.map(({ ticket, approval, duplicates }) => (
                <li key={approval.id} className="card">
                  <div className="portal-ticket-head">
                    <span className="mono">{ticket.key}</span>
                    <span>{group(approval)}</span>
                  </div>
                  <p className="portal-ticket-title">
                    <Link to={`/portal/tickets/${ticket.key}`}>{text(ticket.title_text, ticket.title)}</Link>
                  </p>
                  <p>
                    {ticket.requester_name || ticket.requester_email}
                    {ticket.amount_cents === undefined ? null : ` · ${money(ticket.amount_cents, ticket.currency)}`}
                  </p>
                  {duplicates.length > 0 ? <p className="hint">{t("desk.ticket.duplicates")}</p> : null}
                  <p className="hint">
                    {t("desk.approvals.since")} <Time iso={approval.requested_at} />
                  </p>
                </li>
              ))}
            </ul>
          )
        }
      </Async>
    </>
  );
}
