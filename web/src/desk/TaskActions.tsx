import { useMutation } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { ErrorBox } from "../components/Async";
import { useI18n } from "../i18n";
import { deskApi, type Task, type Ticket } from "./api";
import { HandoffPanel } from "./HandoffPanel";
import { useText } from "./text";
import { useStaleTicket, useTicketUpdate } from "./update";

/** What the server allows the caller to do on a task: send it, record its reference, mark it done. */
export function TaskActions({ ticket, task }: { ticket: Ticket; task: Task }) {
  const allowed = task.allowed ?? [];
  return (
    <>
      {allowed.includes("send") ? <HandoffPanel ticket={ticket} task={task} /> : null}
      {allowed.includes("set_reference") ? <Reference ticket={ticket} task={task} /> : null}
      {allowed.includes("complete") ? <Complete ticket={ticket} task={task} /> : null}
    </>
  );
}

function Reference({ ticket, task }: { ticket: Ticket; task: Task }) {
  const { t } = useI18n();
  const text = useText();
  const update = useTicketUpdate(ticket.key);
  const stale = useStaleTicket(ticket.key);
  const [value, setValue] = useState(task.external_ref ?? "");
  const save = useMutation({ mutationFn: () => deskApi.reference(ticket.key, task.id, { reference: value.trim() }), onSuccess: update, onError: stale });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (value.trim()) save.mutate();
  };
  const id = `ref-${task.id}`;
  return (
    <form onSubmit={submit} className="portal-task-form">
      <div className="portal-field">
        <label htmlFor={id}>{t("desk.task.referenceFor", { task: text(task.label, task.key) })}</label>
        <input id={id} value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" />
      </div>
      <button type="submit" disabled={save.isPending || !value.trim()}>
        {t("desk.task.saveReference")}
      </button>
      {save.error ? <ErrorBox error={save.error} /> : null}
    </form>
  );
}

function Complete({ ticket, task }: { ticket: Ticket; task: Task }) {
  const { t } = useI18n();
  const text = useText();
  const update = useTicketUpdate(ticket.key);
  const stale = useStaleTicket(ticket.key);
  const [note, setNote] = useState("");
  const done = useMutation({
    mutationFn: () => deskApi.complete(ticket.key, task.id, note.trim() ? { note: note.trim() } : {}),
    onSuccess: update,
    onError: stale,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    done.mutate();
  };
  const id = `note-${task.id}`;
  const name = text(task.label, task.key);
  return (
    <form onSubmit={submit} className="portal-task-form">
      <div className="portal-field">
        <label htmlFor={id}>{t("desk.task.note", { task: name })}</label>
        <input id={id} value={note} onChange={(e) => setNote(e.target.value)} autoComplete="off" />
      </div>
      <button type="submit" disabled={done.isPending}>
        {t("desk.task.complete", { task: name })}
      </button>
      {done.error ? <ErrorBox error={done.error} /> : null}
    </form>
  );
}
