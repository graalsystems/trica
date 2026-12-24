import type { ReactNode } from "react";
import { useI18n } from "../i18n";

export function describedBy(id: string, help: string, error: string | undefined, shared: boolean): string | undefined {
  const ids = [help && `${id}-help`, shared && `${id}-shared`, error && `${id}-error`].filter(Boolean);
  return ids.length ? ids.join(" ") : undefined;
}

/** A question: its label (or legend, for a group of choices), what helps to answer it and what is wrong. */
export function FieldShell({
  id,
  label,
  help,
  error,
  required,
  shared = false,
  group = false,
  inline = false,
  children,
}: {
  id: string;
  label: string;
  help?: string;
  error?: string;
  required?: boolean;
  shared?: boolean;
  group?: boolean;
  inline?: boolean;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const name = (
    <>
      {label}
      {required || inline ? null : <span className="muted"> {t("desk.form.optional")}</span>}
    </>
  );
  const notes = (
    <>
      {help ? (
        <p id={`${id}-help`} className="hint">
          {help}
        </p>
      ) : null}
      {shared ? (
        <p id={`${id}-shared`} className="hint">
          {t("desk.form.shared")}
        </p>
      ) : null}
      {error ? (
        <p id={`${id}-error`} className="field-error">
          {error}
        </p>
      ) : null}
    </>
  );
  if (group) {
    return (
      <fieldset className="portal-field">
        <legend>{name}</legend>
        {children}
        {notes}
      </fieldset>
    );
  }
  return (
    <div className={inline ? "portal-field portal-field-inline" : "portal-field"}>
      {inline ? children : null}
      <label htmlFor={id}>{name}</label>
      {inline ? null : children}
      {notes}
    </div>
  );
}
