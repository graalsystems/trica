import type { ReactNode } from "react";
import { useI18n, type MessageKey } from "../../i18n";
import { HEALTH_TONE, HEALTHS, healthOf, workloadWord, type Health, type HealthSubject, type Tone } from "../../inventory/health";

/**
 * A status pill: a tinted ground, a line of its hue, a dot, and its word. The
 * state is read in the word, never in the colour alone (WCAG 1.4.1).
 */
export function Pill({ tone = "neutral", children, value, className }: { tone?: Tone; children: ReactNode; value?: string; className?: string }) {
  return (
    <span className={`pill pill-${tone}${className ? ` ${className}` : ""}`} data-value={value}>
      {children}
    </span>
  );
}

/** The health of an object: ok, warning, critical, unknown or absent. */
export function HealthPill({ value }: { value: Health | string }) {
  const { t } = useI18n();
  const known = (HEALTHS as readonly string[]).includes(value);
  const h = (known ? value : "unknown") as Health;
  return (
    <Pill tone={HEALTH_TONE[h]} value={value} className="health-pill">
      <span className="sr-only">{t("health.label")}: </span>
      {known ? t(`healthState.${h}` as MessageKey) : value}
    </Pill>
  );
}

/**
 * The health pill of an object. On a component_instance, a workload word keeps
 * its own name in the tone of the health it maps to, and a word nobody knows is
 * shown as written.
 */
export function ObjectHealthPill({ object }: { object: HealthSubject }) {
  const { t } = useI18n();
  const word = object.attributes?.health;
  const health = healthOf(object);
  const hardware = typeof word !== "string" || word === "" || (HEALTHS as readonly string[]).includes(word);
  if (object.type !== "component_instance" || object.status === "absent" || hardware) return <HealthPill value={health} />;
  return (
    <Pill tone={HEALTH_TONE[health]} value={word} className="health-pill">
      <span className="sr-only">{t("health.label")}: </span>
      {workloadWord(word) ? t(`workloadHealth.${word}`) : word}
    </Pill>
  );
}
