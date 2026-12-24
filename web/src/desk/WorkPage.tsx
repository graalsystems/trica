import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { Async } from "../components/Async";
import { EmptyState } from "../components/ui/EmptyState";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi, type Work } from "./api";
import { TaskState } from "./StatePill";
import { useGroup, useText } from "./text";

/** The unfinished tasks of the caller's groups: what to do, then what waits on a provider or an earlier step. */
export function WorkPage() {
  const { t } = useI18n();
  usePageTitle(t("desk.nav.work"));
  const queue = useQuery({ queryKey: ["desk", "tasks"], queryFn: ({ signal }) => deskApi.tasks(signal) });
  return (
    <>
      <h1>{t("desk.nav.work")}</h1>
      <Async query={queue}>
        {({ items }) =>
          items.length === 0 ? (
            <EmptyState>{t("desk.work.empty")}</EmptyState>
          ) : (
            <>
              <Tasks title={t("desk.work.toDo")} id="to-do" items={items.filter((w) => w.task.state === "open")} />
              <Tasks title={t("desk.work.waiting")} id="waiting" items={items.filter((w) => w.task.state !== "open")} />
            </>
          )
        }
      </Async>
    </>
  );
}

function Tasks({ title, id, items }: { title: string; id: string; items: Work[] }) {
  const text = useText();
  const group = useGroup();
  if (items.length === 0) return null;
  return (
    <section aria-labelledby={id}>
      <h2 id={id}>{title}</h2>
      <ul className="portal-tickets">
        {items.map(({ ticket, task }) => (
          <li key={task.id} className="card">
            <div className="portal-ticket-head">
              <span className="mono">{ticket.key}</span>
              <TaskState state={task.state} />
            </div>
            <p className="portal-ticket-title">
              <Link to={`/portal/tickets/${ticket.key}`}>
                {text(task.label, task.key)} — {text(ticket.title_text, ticket.title)}
              </Link>
            </p>
            <p className="hint">{group(task)}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}
