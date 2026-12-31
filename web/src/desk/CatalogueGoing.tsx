import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { Time } from "../components/Time";
import { useI18n } from "../i18n";
import { deskApi } from "./api";
import { isOpen } from "./catalogue";
import { TicketState } from "./StatePill";
import { useText } from "./text";

/** How many open requests the home lists before "see all". */
const SHOWN = 5;

/**
 * What is already going on for the caller: their latest open requests and the approvals and tasks
 * waiting for them. Each part has its own query: one that fails, or has nothing, is left out, and
 * with nothing at all the block is not in the page.
 */
export function Going() {
  const { t, tp } = useI18n();
  const text = useText();
  const tickets = useQuery({ queryKey: ["desk", "tickets", "home"], queryFn: ({ signal }) => deskApi.tickets({ limit: 50, offset: 0 }, signal) });
  const approvals = useQuery({ queryKey: ["desk", "approvals"], queryFn: ({ signal }) => deskApi.approvals(signal) });
  const tasks = useQuery({ queryKey: ["desk", "tasks"], queryFn: ({ signal }) => deskApi.tasks(signal) });

  const open = (tickets.data?.items ?? [])
    .filter((ticket) => isOpen(ticket.state))
    .sort((a, b) => b.updated_at.localeCompare(a.updated_at))
    .slice(0, SHOWN);
  const waiting = approvals.data?.items.length ?? 0;
  const todo = tasks.data?.items.length ?? 0;
  if (open.length === 0 && waiting === 0 && todo === 0) return null;

  return (
    <section className="portal-going" aria-labelledby="portal-going">
      <h2 id="portal-going">{t("desk.home.going")}</h2>
      {waiting > 0 || todo > 0 ? (
        <ul className="portal-counts">
          {waiting > 0 ? (
            <li>
              <Link to="/portal/approvals">{tp("desk.home.approvals", waiting)}</Link>
            </li>
          ) : null}
          {todo > 0 ? (
            <li>
              <Link to="/portal/work">{tp("desk.home.tasks", todo)}</Link>
            </li>
          ) : null}
        </ul>
      ) : null}
      {open.length > 0 ? (
        <>
          <h3>{t("desk.home.open")}</h3>
          <ul className="portal-open">
            {open.map((ticket) => (
              <li key={ticket.id}>
                <Link to={`/portal/tickets/${encodeURIComponent(ticket.key)}`}>
                  <span className="mono">{ticket.key}</span> {text(ticket.title_text, ticket.title)}
                </Link>
                <TicketState state={ticket.state} />
                <span className="hint">
                  <Time iso={ticket.updated_at} />
                </span>
              </li>
            ))}
          </ul>
          <p>
            <Link to="/portal/tickets">{t("desk.home.seeAll")}</Link>
          </p>
        </>
      ) : null}
    </section>
  );
}
