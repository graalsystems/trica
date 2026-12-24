// The health of an application or of its instances, in the words the
// deployment tool uses (the schema's component_instance.health): not the
// ok/warning/critical of hardware.
import { Pill } from "../components/ui";
import { useI18n, type MessageKey } from "../i18n";
import type { Tone } from "../inventory/health";

const TONES: Record<string, Tone> = {
  Healthy: "ok",
  Progressing: "warn",
  Suspended: "warn",
  Degraded: "danger",
  Missing: "danger",
  Unknown: "neutral",
};

export function AppHealth({ value }: { value: string | undefined }) {
  const { t } = useI18n();
  if (!value) return <span className="muted">—</span>;
  const known = value in TONES;
  return (
    <Pill tone={known ? TONES[value] : "neutral"} value={value} className="health-pill">
      {known ? t(`appHealth.${value}` as MessageKey) : value}
    </Pill>
  );
}
