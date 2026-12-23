// The health of an object as the UI shows it: what the schema's `health`
// attribute says (ok, warning, critical, unknown, absent), and absent for an
// object the inventory no longer sees. Nothing is inferred from a name; a value
// the schema does not list (a newer server) is shown as unknown.

export const HEALTHS = ["ok", "warning", "critical", "unknown", "absent"] as const;
export type Health = (typeof HEALTHS)[number];

/**
 * The health words of a workload, as the deployment tool reports them on a
 * component_instance (Argo CD). Progressing is a rollout not finished yet, so a
 * warning. Suspended is a pause somebody or a schedule asked for: neither a
 * fault nor proof of health, so it stays neutral.
 */
export const WORKLOAD_HEALTH = {
  Healthy: "ok",
  Progressing: "warning",
  Suspended: "unknown",
  Degraded: "critical",
  Missing: "critical",
  Unknown: "unknown",
} as const satisfies Record<string, Health>;
export type WorkloadWord = keyof typeof WORKLOAD_HEALTH;

export function workloadWord(v: unknown): v is WorkloadWord {
  return typeof v === "string" && Object.hasOwn(WORKLOAD_HEALTH, v);
}

/** What this module reads of an object. */
export type HealthSubject = { type?: string; status?: string; attributes?: Record<string, unknown> };

/**
 * The health of an object. A component_instance's attribute is free text, so a
 * workload word there is mapped to a health; hardware words are read as they are.
 */
export function healthOf(obj: HealthSubject): Health {
  if (obj.status === "absent") return "absent";
  const h = obj.attributes?.health;
  if (obj.type === "component_instance" && workloadWord(h)) return WORKLOAD_HEALTH[h];
  return typeof h === "string" && (HEALTHS as readonly string[]).includes(h) ? (h as Health) : "unknown";
}

/** Worst first: what needs attention leads. */
export const SEVERITY: Record<Health, number> = { critical: 0, warning: 1, unknown: 2, absent: 3, ok: 4 };

export type Tone = "ok" | "warn" | "danger" | "info" | "declared" | "neutral" | "absent";

export const HEALTH_TONE: Record<Health, Tone> = {
  ok: "ok",
  warning: "warn",
  critical: "danger",
  unknown: "neutral",
  absent: "absent",
};

/** A number from an attribute, when it is one. */
export function num(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}
