import { useCallback } from "react";
import { useI18n } from "../i18n";

/** A label of the definitions, keyed by language: the reader's, else English, else the fallback. */
export function useText(): (label: Record<string, string> | undefined, fallback?: string) => string {
  const { locale } = useI18n();
  return useCallback((label, fallback = "") => label?.[locale] || label?.en || fallback, [locale]);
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
