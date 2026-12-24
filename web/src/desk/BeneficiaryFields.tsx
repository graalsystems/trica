import { useI18n } from "../i18n";
import { FieldShell, describedBy } from "./FieldShell";
import type { Who } from "./form";

/** Who the request is for, where the type lets the caller file for somebody else. */
export function BeneficiaryFields({
  who,
  mayBeMe,
  errors,
  onChange,
}: {
  who: Who;
  mayBeMe: boolean;
  errors: Record<string, string>;
  onChange: (who: Who) => void;
}) {
  const { t } = useI18n();
  const kinds = [...(mayBeMe ? (["me"] as const) : []), "colleague" as const, "arrival" as const];
  const input = (field: "email" | "name" | "arrival_date" | "entity", type: string) => {
    const id = `for-${field}`;
    const error = errors[`for.${field}`];
    return (
      <FieldShell id={id} label={t(`desk.for.${field}`)} error={error} required>
        <input
          id={id}
          type={type}
          value={who[field]}
          autoComplete="off"
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy(id, "", error, false)}
          onChange={(e) => onChange({ ...who, [field]: e.target.value })}
        />
      </FieldShell>
    );
  };
  return (
    <fieldset className="portal-field">
      <legend>{t("desk.for.title")}</legend>
      <ul className="portal-choices">
        {kinds.map((k, i) => (
          <li key={k}>
            <label className="portal-choice">
              <input type="radio" id={i === 0 ? "for" : undefined} name="for" checked={who.kind === k} onChange={() => onChange({ ...who, kind: k })} />
              <span>{t(`desk.for.${k}`)}</span>
            </label>
          </li>
        ))}
      </ul>
      {errors.for ? <p className="field-error">{errors.for}</p> : null}
      {who.kind === "colleague" ? input("email", "email") : null}
      {who.kind === "arrival" ? (
        <>
          {input("name", "text")}
          {input("arrival_date", "date")}
          {input("entity", "text")}
        </>
      ) : null}
    </fieldset>
  );
}
