import { Pill } from "../components/ui/Pill";
import { useI18n, type MessageKey } from "../i18n";
import type { Tone } from "../inventory/health";

const TICKET: Record<string, Tone> = {
  awaiting_approval: "warn",
  open: "info",
  in_progress: "info",
  on_hold: "warn",
  resolved: "ok",
  closed: "neutral",
  rejected: "danger",
  cancelled: "neutral",
};

/** The state of a ticket, in words; a state this page does not know is shown as sent. */
export function TicketState({ state }: { state: string }) {
  const { t } = useI18n();
  const tone = TICKET[state];
  return (
    <Pill tone={tone ?? "neutral"} value={state}>
      {tone ? t(`desk.state.${state}` as MessageKey) : state}
    </Pill>
  );
}
