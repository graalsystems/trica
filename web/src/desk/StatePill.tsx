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

const LINE: Record<string, Tone> = { pending: "neutral", requested: "warn", approved: "ok", rejected: "danger", cancelled: "neutral" };
const TASK: Record<string, Tone> = { pending: "neutral", open: "info", waiting_external: "warn", done: "ok", cancelled: "neutral" };

/** A state in words, under the given family of messages; one this page does not know is shown as sent. */
function State({ family, tones, state }: { family: string; tones: Record<string, Tone>; state: string }) {
  const { t } = useI18n();
  const tone = Object.hasOwn(tones, state) ? tones[state] : undefined;
  return (
    <Pill tone={tone ?? "neutral"} value={state}>
      {tone ? t(`${family}.${state}` as MessageKey) : state}
    </Pill>
  );
}

export const TicketState = ({ state }: { state: string }) => <State family="desk.state" tones={TICKET} state={state} />;
export const LineState = ({ state }: { state: string }) => <State family="desk.line" tones={LINE} state={state} />;
export const TaskState = ({ state }: { state: string }) => <State family="desk.task" tones={TASK} state={state} />;
