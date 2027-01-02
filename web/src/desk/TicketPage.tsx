import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useLocation, useParams } from "react-router";
import { Async, ErrorBox } from "../components/Async";
import { Time } from "../components/Time";
import { Card } from "../components/ui/Card";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi, type Ticket } from "./api";
import { CommentBox } from "./CommentBox";
import { DeviceAnswer } from "./DeviceAnswer";
import { DecisionPanel } from "./DecisionPanel";
import { webAddress } from "./links";
import { LineState, TaskState, TicketState } from "./StatePill";
import { TaskActions } from "./TaskActions";
import { useAnswer, useGroup, useMoney, useText } from "./text";
import { TurnTicket } from "./TurnTicket";

export function TicketPage() {
  const { key = "" } = useParams();
  const query = useQuery({ queryKey: ["desk", "ticket", key], queryFn: ({ signal }) => deskApi.ticket(key, signal) });
  usePageTitle(key);
  return <Async query={query}>{(ticket) => <TicketView key={ticket.id} ticket={ticket} />}</Async>;
}

function TicketView({ ticket }: { ticket: Ticket }) {
  const { t, number } = useI18n();
  const text = useText();
  const money = useMoney();
  const answer = useAnswer();
  const group = useGroup();
  // Set by the form that has just filed this ticket.
  const filed = (useLocation().state as { filed?: boolean } | null)?.filed === true;
  const person = ticket.requester_name || ticket.requester_email || "";
  // A blocked action is the server's reason why the caller may not act, when they might have.
  const humanOnly = ticket.blocked.some((b) => b.action === "decide" && b.reason === "human-only");

  return (
    <>
      <p>
        <Link to="/portal/tickets">{t("desk.ticket.back")}</Link>
      </p>
      <p className="portal-ticket-head">
        <span className="mono">{ticket.key}</span>
        <TicketState state={ticket.state} />
      </p>
      <h1>{text(ticket.title_text, ticket.title)}</h1>
      {filed ? (
        <p role="status" className="notice">
          {t("desk.tickets.filed", { key: ticket.key })}
        </p>
      ) : null}
      <dl className="facts">
        <div>
          <dt>{t("desk.ticket.for")}</dt>
          <dd>
            {person}
            {ticket.arrival ? ` (${t("desk.ticket.arrives", { date: ticket.arrival.date, entity: ticket.arrival.entity })})` : null}
          </dd>
        </div>
        {ticket.filed_by_email && ticket.filed_by_email !== ticket.requester_email ? (
          <div>
            <dt>{t("desk.ticket.filedBy")}</dt>
            <dd>{ticket.filed_by_email}</dd>
          </div>
        ) : null}
        <div>
          <dt>{t("desk.ticket.filed")}</dt>
          <dd>
            <Time iso={ticket.created_at} />
          </dd>
        </div>
        {ticket.amount_cents === undefined ? null : (
          <div>
            <dt>{t("desk.ticket.amount")}</dt>
            <dd>{money(ticket.amount_cents, ticket.currency)}</dd>
          </div>
        )}
      </dl>

      {ticket.duplicates.length > 0 ? (
        <div role="note" className="notice">
          <p>{t("desk.ticket.duplicates")}</p>
          <ul>
            {ticket.duplicates.map((d) => (
              <li key={d.key}>
                <Link to={`/portal/tickets/${d.key}`}>{d.key}</Link> <TicketState state={d.state} />
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {humanOnly ? <p className="notice">{t("desk.decision.humanOnly")}</p> : null}
      {ticket.allowed.includes("decide")
        ? ticket.approvals.filter((a) => a.may_decide).map((a) => <DecisionPanel key={a.id} ticket={ticket} approval={a} />)
        : null}

      {ticket.answers.length > 0 ? (
        <Card title={t("desk.ticket.answers")} titleId="answers">
          <dl className="facts">
            {ticket.answers.map((a) => (
              <div key={a.field}>
                <dt>{text(a.label, a.field)}</dt>
                <dd>{a.object ? <DeviceAnswer device={a.object} /> : answer(a)}</dd>
              </div>
            ))}
          </dl>
        </Card>
      ) : null}

      {ticket.approvals.length > 0 ? (
        <Card title={t("desk.ticket.approvals")} titleId="approvals">
          <ol className="portal-steps">
            {ticket.approvals.map((a) => (
              <li key={a.id}>
                <span>
                  <span className="hint">{t("desk.plan.step", { n: number(a.stage) })}</span>{" "}
                  <span>{group(a)}</span>
                </span>
                <LineState state={a.state} />
                {a.blocked ? <p className="field-error">{t("desk.plan.blocked")}</p> : null}
                {a.decided_at ? (
                  <p className="hint">
                    {a.decided_by_name || a.decided_by_email} · <Time iso={a.decided_at} />
                  </p>
                ) : null}
                {a.comment ? <p className="portal-body">{a.comment}</p> : null}
              </li>
            ))}
          </ol>
        </Card>
      ) : null}

      {ticket.tasks.length > 0 ? (
        <Card title={t("desk.ticket.tasks")} titleId="tasks">
          <ol className="portal-steps">
            {ticket.tasks.map((task) => (
              <li key={task.id}>
                <span>{text(task.label, task.key)}</span>
                <TaskState state={task.state} />
                {task.external_ref ? (
                  <p className="hint">
                    {t("desk.task.reference", { ref: task.external_ref })}{" "}
                    {webAddress(task.external_url) ? (
                      <a href={webAddress(task.external_url)} target="_blank" rel="noreferrer noopener">
                        {t("desk.handoff.open")}
                      </a>
                    ) : null}
                  </p>
                ) : null}
                {task.handoff_text ? (
                  <details>
                    <summary>{t("desk.handoff.sentText")}</summary>
                    <pre className="portal-handoff-text">{task.handoff_text}</pre>
                  </details>
                ) : null}
                {task.result_note ? <p className="portal-body">{task.result_note}</p> : null}
                <TaskActions ticket={ticket} task={task} />
              </li>
            ))}
          </ol>
        </Card>
      ) : null}

      <Card title={t("desk.ticket.comments")} titleId="comments">
        {ticket.comments.length === 0 ? <p className="hint">{t("desk.comment.none")}</p> : null}
        <ul className="portal-comments">
          {ticket.comments.map((c) => (
            <li key={c.id}>
              <p className="hint">
                {c.author_name || c.author_email || c.author_kind} · <Time iso={c.created_at} />
                {c.visibility === "internal" ? ` · ${t("desk.comment.internalMark")}` : null}
              </p>
              <p className="portal-body">{c.body}</p>
            </li>
          ))}
        </ul>
        {ticket.allowed.includes("comment") ? <CommentBox ticket={ticket} /> : null}
      </Card>

      {ticket.allowed.includes("resolve") ? <TurnTicket ticket={ticket} turn="resolve" /> : null}
      {ticket.allowed.includes("reopen") ? <TurnTicket ticket={ticket} turn="reopen" /> : null}
      {ticket.allowed.includes("cancel") ? <Cancel ticket={ticket} /> : null}
    </>
  );
}

/** Withdrawing a ticket asks twice: it cannot be undone. */
function Cancel({ ticket }: { ticket: Ticket }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [asking, setAsking] = useState(false);
  const cancel = useMutation({
    mutationFn: () => deskApi.cancel(ticket.key),
    onSuccess: (next) => {
      client.setQueryData(["desk", "ticket", ticket.key], next);
      void client.invalidateQueries({ queryKey: ["desk", "tickets"] });
    },
  });
  return (
    <div className="actions">
      {asking ? (
        <>
          <span>{t("desk.ticket.cancelConfirm")}</span>
          <button type="button" className="danger" autoFocus onClick={() => cancel.mutate()} disabled={cancel.isPending}>
            {t("desk.ticket.cancelYes")}
          </button>
          <button type="button" onClick={() => setAsking(false)}>
            {t("desk.ticket.cancelNo")}
          </button>
        </>
      ) : (
        <button type="button" className="danger" onClick={() => setAsking(true)}>
          {t("desk.ticket.cancel")}
        </button>
      )}
      {cancel.error ? <ErrorBox error={cancel.error} /> : null}
    </div>
  );
}
