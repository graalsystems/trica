import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { ErrorBox } from "../components/Async";
import { useI18n } from "../i18n";
import { deskApi, type Ticket } from "./api";

/** A comment on a ticket; an internal note where the server says the caller may write one. */
export function CommentBox({ ticket }: { ticket: Ticket }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [body, setBody] = useState("");
  const [internal, setInternal] = useState(false);
  const [key, setKey] = useState(() => crypto.randomUUID());
  const add = useMutation({
    mutationFn: () =>
      deskApi.comment(ticket.key, { body: body.trim(), visibility: internal ? "internal" : "public", idempotency_key: key }),
    onSuccess: () => {
      setBody("");
      setInternal(false);
      setKey(crypto.randomUUID());
      void client.invalidateQueries({ queryKey: ["desk", "ticket", ticket.key] });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (body.trim()) add.mutate();
  };
  return (
    <form onSubmit={submit}>
      <div className="portal-field">
        <label htmlFor="comment">{t("desk.comment.label")}</label>
        <textarea id="comment" rows={3} value={body} onChange={(e) => setBody(e.target.value)} />
      </div>
      {ticket.allowed.includes("comment_internal") ? (
        <div className="portal-field portal-field-inline">
          <input type="checkbox" id="internal" checked={internal} onChange={(e) => setInternal(e.target.checked)} />
          <label htmlFor="internal">{t("desk.comment.internal")}</label>
        </div>
      ) : null}
      <button type="submit" disabled={add.isPending || !body.trim()}>
        {t("desk.comment.send")}
      </button>
      {add.error ? <ErrorBox error={add.error} /> : null}
    </form>
  );
}
