import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { ApiError } from "../api/client";
import { Async, ErrorBox } from "../components/Async";
import { useI18n } from "../i18n";
import { deskApi, type Handoff, type Task, type Ticket } from "./api";
import { webAddress } from "./links";
import { useStaleTicket, useTicketUpdate } from "./update";

/**
 * Handing an external task to its provider. The exact text that leaves is on the screen
 * before anything can be clicked; the click names that text by its digest, so a text that
 * changed meanwhile is refused and shown again.
 */
export function HandoffPanel({ ticket, task }: { ticket: Ticket; task: Task }) {
  const client = useQueryClient();
  const key = ["desk", "handoff", ticket.key, task.id, ticket.version];
  const handoff = useQuery({ queryKey: key, queryFn: ({ signal }) => deskApi.handoff(ticket.key, task.id, signal) });
  return (
    <Async query={handoff}>
      {(text) => <Send ticket={ticket} task={task} handoff={text} reread={() => void client.invalidateQueries({ queryKey: key })} />}
    </Async>
  );
}

function Send({ ticket, task, handoff, reread }: { ticket: Ticket; task: Task; handoff: Handoff; reread: () => void }) {
  const { t } = useI18n();
  const update = useTicketUpdate(ticket.key);
  const stale = useStaleTicket(ticket.key);
  const [reference, setReference] = useState("");
  const [copied, setCopied] = useState(false);
  const send = useMutation({
    mutationFn: () =>
      deskApi.send(ticket.key, task.id, {
        digest: handoff.digest,
        ...(reference.trim() ? { reference: reference.trim() } : {}),
      }),
    onSuccess: update,
    onError: (e) => {
      stale(e);
      if (e instanceof ApiError && e.status === 409) reread();
    },
  });
  const copy = () => {
    void navigator.clipboard?.writeText(`${handoff.title}\n\n${handoff.body}`).then(() => setCopied(true));
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    send.mutate();
  };
  const url = webAddress(handoff.new_ticket_url);
  const id = `handoff-${task.id}`;

  return (
    <section className="portal-handoff" aria-labelledby={id}>
      <h3 id={id}>{t("desk.handoff.title", { provider: handoff.provider })}</h3>
      <p>{t(handoff.automatic ? "desk.handoff.automatic" : "desk.handoff.manual")}</p>
      <figure>
        <figcaption className="hint">{t("desk.handoff.text")}</figcaption>
        <pre className="portal-handoff-text" tabIndex={0}>
          {`${handoff.title}\n\n${handoff.body}`}
        </pre>
      </figure>
      <div className="actions">
        {handoff.automatic ? null : (
          <button type="button" onClick={copy}>
            {copied ? t("app.copied") : t("app.copy")}
          </button>
        )}
        {!handoff.automatic && url ? (
          <a className="button" href={url} target="_blank" rel="noreferrer noopener">
            {t("desk.handoff.open")}
          </a>
        ) : null}
      </div>
      <form onSubmit={submit}>
        {handoff.automatic ? null : (
          <div className="portal-field">
            <label htmlFor={`${id}-ref`}>{t("desk.handoff.reference")}</label>
            <input id={`${id}-ref`} value={reference} onChange={(e) => setReference(e.target.value)} autoComplete="off" />
          </div>
        )}
        <button type="submit" className="primary" disabled={send.isPending}>
          {t(handoff.automatic ? "desk.handoff.send" : "desk.handoff.sent")}
        </button>
      </form>
      {send.error ? <ErrorBox error={send.error} /> : null}
    </section>
  );
}
