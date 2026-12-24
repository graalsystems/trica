import { useI18n } from "../i18n";
import type { Preview } from "./api";
import { useGroup, useMoney, useText } from "./text";

/** What filing would do: the amount and who will decide, step by step. Nothing is written yet. */
export function ApprovalPlan({ preview }: { preview: Preview }) {
  const { t, number } = useI18n();
  const money = useMoney();
  const text = useText();
  const group = useGroup();
  const stages = [...new Set(preview.approvals.map((l) => l.stage))].sort((a, b) => a - b);
  return (
    <section className="card" aria-labelledby="plan-title">
      <h2 id="plan-title" tabIndex={-1}>
        {t("desk.plan.title")}
      </h2>
      <p>
        <strong>{text(preview.title_text, preview.title)}</strong>
        {preview.amount_cents === undefined ? null : ` — ${money(preview.amount_cents, preview.currency)}`}
      </p>
      {stages.length === 0 ? (
        <p>{t("desk.plan.none")}</p>
      ) : (
        <ol className="portal-plan">
          {stages.map((stage, i) => (
            <li key={stage}>
              <span className="hint">{t("desk.plan.step", { n: number(i + 1) })}</span>
              <ul>
                {preview.approvals
                  .filter((l) => l.stage === stage)
                  .map((l) => (
                    <li key={l.group}>
                      <span>{group(l)}</span>
                      {l.blocked ? <p className="field-error">{t("desk.plan.blocked")}</p> : null}
                    </li>
                  ))}
              </ul>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
