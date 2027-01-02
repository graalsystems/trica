import { useQuery } from "@tanstack/react-query";
import { useI18n } from "../i18n";
import { deskApi } from "./api";
import { FieldShell, describedBy } from "./FieldShell";
import { useDebounced } from "./useDebounced";
import type { Who } from "./form";

/** Who the request is for, where the type lets the caller file for somebody else. */
export function BeneficiaryFields({
  type,
  who,
  mayBeMe,
  errors,
  onChange,
}: {
  /** The type being filed: the search of people is allowed for the callers it lets file on behalf. */
  type: string;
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
      {who.kind === "colleague" ? <ColleagueSearch type={type} who={who} error={errors["for.email"]} onChange={onChange} /> : null}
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

/** Choosing a colleague: a search by name or address among the people of the inventory. An address it does not know can still be typed in full. */
function ColleagueSearch({ type, who, error, onChange }: { type: string; who: Who; error?: string; onChange: (who: Who) => void }) {
  const { t, number } = useI18n();
  const id = "for-email";
  const typed = who.email.trim();
  const asked = useDebounced(typed);
  const people = useQuery({
    queryKey: ["desk", "people", type, asked],
    queryFn: ({ signal }) => deskApi.people(type, asked, signal),
    enabled: asked.length >= MIN_SEARCH,
    retry: false,
  });
  // What is shown follows what was asked, not what is being typed.
  const found = asked === typed && typed.length >= MIN_SEARCH && people.data ? people.data.items : [];
  const exact = found.length === 1 && found[0]?.email.toLowerCase() === typed.toLowerCase();
  return (
    <FieldShell id={id} label={t("desk.for.search")} help={t("desk.for.searchHint")} error={error} required>
      <input
        id={id}
        type="text"
        value={who.email}
        autoComplete="off"
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy(id, t("desk.for.searchHint"), error, false)}
        onChange={(e) => onChange({ ...who, email: e.target.value })}
      />
      {found.length > 0 && !exact ? (
        <>
          <p className="hint" role="status">
            {t("desk.for.results", { n: number(found.length) })}
          </p>
          <ul className="portal-choices">
            {found.map((p) => (
              <li key={p.email}>
                <button type="button" onClick={() => onChange({ ...who, email: p.email })}>
                  {p.name ? `${p.name} — ${p.email}` : p.email}
                </button>
              </li>
            ))}
          </ul>
        </>
      ) : asked === typed && typed.length >= MIN_SEARCH && people.isSuccess && !exact ? (
        <p className="hint" role="status">
          {t("desk.for.noResults")}
        </p>
      ) : null}
    </FieldShell>
  );
}

/** The fewest characters the server searches for. */
const MIN_SEARCH = 3;
