import { useCallback } from "react";
import { useI18n } from "../i18n";
import type { Answer } from "./api";

/** A label of the definitions, keyed by language: the reader's, else English, else the fallback. */
export function useText(): (label: Record<string, string> | undefined, fallback?: string) => string {
  const { locale } = useI18n();
  return useCallback((label, fallback = "") => label?.[locale] || label?.en || fallback, [locale]);
}

/** The group that holds a step or a task, by name: the holder when one is set, its key without a label. */
export function useGroup(): (of: {
  group: string;
  group_label?: Record<string, string>;
  holder?: string;
  holder_label?: Record<string, string>;
}) => string {
  const text = useText();
  return useCallback((of) => (of.holder ? text(of.holder_label, of.holder) : text(of.group_label, of.group)), [text]);
}

/** An amount the API gives in cents, without tax. */
export function useMoney(): (cents: number, currency?: string) => string {
  const { locale } = useI18n();
  return useCallback(
    (cents, currency) =>
      new Intl.NumberFormat(locale, currency ? { style: "currency", currency } : { minimumFractionDigits: 2 }).format(cents / 100),
    [locale],
  );
}

/** An answer of a filed form, in words. */
export function useAnswer(): (a: Answer) => string {
  const { t, number } = useI18n();
  const text = useText();
  const money = useMoney();
  return (a) => {
    if (a.kind === "object") return (a.value as { text?: string } | null)?.text ?? a.object?.name ?? "";
    if (a.choices.length > 0) return a.choices.map((c) => text(c.label, c.key)).join(", ");
    if (typeof a.value === "boolean") return t(a.value ? "app.yes" : "app.no");
    if (typeof a.value === "number") return a.kind === "amount" ? money(a.value, a.currency) : number(a.value);
    return Array.isArray(a.value) ? a.value.join(", ") : String(a.value);
  };
}
