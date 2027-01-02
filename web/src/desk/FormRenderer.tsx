import { useI18n } from "../i18n";
import type { Field } from "./api";
import { FieldShell, describedBy } from "./FieldShell";
import { DeviceField } from "./DeviceField";
import { isObject, NO_OBJECT, type Value, type Values } from "./form";
import { useMoney, useText } from "./text";

/** Beyond this many choices, a list to pick from replaces the cards. */
const MAX_CARDS = 6;

/**
 * The questions of a request type, in its order. The grammar of this version has no
 * condition on a question (only on approvals and tasks), so every one is always asked.
 */
export function FormRenderer({
  type,
  fields,
  values,
  errors,
  person,
  onChange,
}: {
  type: string;
  fields: Field[];
  values: Values;
  errors: Record<string, string>;
  /** Whose devices an object field offers: undefined for the caller, null for nobody the inventory knows yet, else an address. */
  person?: string | null;
  onChange: (key: string, value: Value) => void;
}) {
  return fields.map((f) =>
    f.kind === "object" ? (
      <DeviceField
        key={f.key}
        type={type}
        field={f}
        person={person}
        value={objectOf(values[f.key])}
        error={errors[f.key]}
        onChange={(v) => onChange(f.key, v)}
      />
    ) : (
      <Question key={f.key} field={f} value={values[f.key]} error={errors[f.key]} onChange={(v) => onChange(f.key, v)} />
    ),
  );
}

const objectOf = (v: Value | undefined) => (isObject(v) ? v : NO_OBJECT);

function Question({
  field,
  value,
  error,
  onChange,
}: {
  field: Field;
  value: Value | undefined;
  error?: string;
  onChange: (v: string | boolean | string[]) => void;
}) {
  const { t } = useI18n();
  const text = useText();
  const money = useMoney();
  const id = `f-${field.key}`;
  const label = text(field.label, field.key);
  const help = text(field.help);
  const s = typeof value === "string" ? value : "";
  const shell = { id, label, help, error, required: field.required, shared: field.share_with_provider };
  const described = describedBy(id, help, error, field.share_with_provider);
  const control = { id, name: field.key, "aria-invalid": error ? true : undefined, "aria-describedby": described };
  const price = (cents: number | undefined, currency: string | undefined) => (cents === undefined ? "" : money(cents, currency));

  if (field.kind === "boolean") {
    return (
      <FieldShell {...shell} inline>
        <input type="checkbox" {...control} checked={value === true} onChange={(e) => onChange(e.target.checked)} />
      </FieldShell>
    );
  }
  if (field.kind === "multi_choice" || (field.kind === "choice" && field.choices.length <= MAX_CARDS)) {
    const many = field.kind === "multi_choice";
    const chosen = Array.isArray(value) ? value : s ? [s] : [];
    return (
      <FieldShell {...shell} group>
        <ul className="portal-choices">
          {field.choices.map((c, i) => (
            <li key={c.key}>
              <label className="portal-choice">
                <input
                  type={many ? "checkbox" : "radio"}
                  // The first one carries the id, for the link of the error summary.
                  id={i === 0 ? id : undefined}
                  name={field.key}
                  value={c.key}
                  checked={chosen.includes(c.key)}
                  aria-describedby={described}
                  onChange={(e) =>
                    onChange(many ? (e.target.checked ? [...chosen, c.key] : chosen.filter((k) => k !== c.key)) : c.key)
                  }
                />
                <span>{text(c.label, c.key)}</span>
                {c.price_cents === undefined ? null : <span className="portal-price">{price(c.price_cents, c.currency)}</span>}
              </label>
            </li>
          ))}
        </ul>
      </FieldShell>
    );
  }
  return (
    <FieldShell {...shell}>
      {field.kind === "choice" ? (
        <select {...control} value={s} onChange={(e) => onChange(e.target.value)}>
          <option value="">{t("desk.form.choose")}</option>
          {field.choices.map((c) => (
            <option key={c.key} value={c.key}>
              {c.price_cents === undefined ? text(c.label, c.key) : `${text(c.label, c.key)} — ${price(c.price_cents, c.currency)}`}
            </option>
          ))}
        </select>
      ) : field.kind === "long_text" ? (
        <textarea {...control} rows={5} maxLength={field.max_length} value={s} onChange={(e) => onChange(e.target.value)} />
      ) : (
        <input
          {...control}
          type={field.kind === "date" ? "date" : "text"}
          inputMode={field.kind === "number" ? "numeric" : field.kind === "amount" ? "decimal" : undefined}
          maxLength={field.kind === "text" ? field.max_length : undefined}
          value={s}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
      {field.kind === "amount" && field.currency ? <span className="unit">{field.currency}</span> : null}
    </FieldShell>
  );
}
