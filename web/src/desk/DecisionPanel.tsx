import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { ApiError } from "../api/client";
import { ErrorBox } from "../components/Async";
import { Card } from "../components/ui/Card";
import { useI18n } from "../i18n";
import { deskApi, type Approval, type Ticket } from "./api";
import { useGroup } from "./text";

/**
 * The decision on one approval line, by the person who holds it. A rejection needs a
 * reason. The server alone decides who may: a refusal is shown as it words it.
 */
export function DecisionPanel({ ticket, approval }: { ticket: Ticket; approval: Approval }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const group = useGroup();
  const [reason, setReason] = useState("");
  const [missing, setMissing] = useState(false);
  const decide = useMutation({
    mutationFn: (verdict: "approve" | "reject") =>
      deskApi.decide(ticket.key, approval.id, { verdict, ...(reason.trim() ? { reason: reason.trim() } : {}) }),
    onSuccess: (next) => {
      client.setQueryData(["desk", "ticket", ticket.key], next);
      void client.invalidateQueries({ queryKey: ["desk", "approvals"] });
      void client.invalidateQueries({ queryKey: ["desk", "tickets"] });
    },
    // Somebody was faster, or the ticket moved: show what it is now.
    onError: (e) => {
      if (e instanceof ApiError && e.status === 409) void client.invalidateQueries({ queryKey: ["desk", "ticket", ticket.key] });
    },
  });

  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const verdict = (e.nativeEvent as SubmitEvent).submitter?.getAttribute("value") === "reject" ? "reject" : "approve";
    const lacks = verdict === "reject" && !reason.trim();
    setMissing(lacks);
    if (lacks) document.getElementById(`reason-${approval.id}`)?.focus();
    else decide.mutate(verdict);
  };
  const error = `reason-error-${approval.id}`;

  return (
    <Card title={t("desk.decision.title")} titleId={`decision-${approval.id}`}>
      <p>{t("desk.decision.as", { group: group(approval) })}</p>
      <form onSubmit={submit} noValidate>
        <div className="portal-field">
          <label htmlFor={`reason-${approval.id}`}>{t("desk.decision.reason")}</label>
          <textarea
            id={`reason-${approval.id}`}
            rows={3}
            value={reason}
            aria-invalid={missing ? true : undefined}
            aria-describedby={missing ? error : undefined}
            onChange={(e) => setReason(e.target.value)}
          />
          {missing ? (
            <p id={error} className="field-error" role="alert">
              {t("desk.decision.reasonRequired")}
            </p>
          ) : null}
        </div>
        <div className="actions">
          <button type="submit" value="approve" className="primary" disabled={decide.isPending}>
            {t("desk.decision.approve")}
          </button>
          <button type="submit" value="reject" className="danger" disabled={decide.isPending}>
            {t("desk.decision.reject")}
          </button>
        </div>
      </form>
      {decide.error ? <ErrorBox error={decide.error} /> : null}
    </Card>
  );
}
