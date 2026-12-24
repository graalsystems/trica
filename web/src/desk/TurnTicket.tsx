import { useMutation } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { ErrorBox } from "../components/Async";
import { useI18n } from "../i18n";
import { deskApi, type Ticket } from "./api";
import { useStaleTicket, useTicketUpdate } from "./update";

/** Reopening a resolved ticket, or resolving one whose tasks are finished, with a word to say why. */
export function TurnTicket({ ticket, turn }: { ticket: Ticket; turn: "reopen" | "resolve" }) {
  const { t } = useI18n();
  const update = useTicketUpdate(ticket.key);
  const stale = useStaleTicket(ticket.key);
  const [comment, setComment] = useState("");
  const act = useMutation({
    mutationFn: () => deskApi[turn](ticket.key, comment.trim() ? { comment: comment.trim() } : {}),
    onSuccess: update,
    onError: stale,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    act.mutate();
  };
  return (
    <form onSubmit={submit} className="portal-task-form">
      <div className="portal-field">
        <label htmlFor={`${turn}-comment`}>{t(`desk.turn.${turn}Comment`)}</label>
        <input id={`${turn}-comment`} value={comment} onChange={(e) => setComment(e.target.value)} autoComplete="off" />
      </div>
      <button type="submit" disabled={act.isPending}>
        {t(`desk.turn.${turn}`)}
      </button>
      {act.error ? <ErrorBox error={act.error} /> : null}
    </form>
  );
}
