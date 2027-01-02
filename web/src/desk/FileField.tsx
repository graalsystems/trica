import { useRef, useState, type DragEvent } from "react";
import { ApiError } from "../api/client";
import { useI18n } from "../i18n";
import { deskApi, type Attachment, type Field } from "./api";
import { FieldShell, describedBy } from "./FieldShell";
import { fileProblem, sizeOf } from "./files";
import { useText } from "./text";

/**
 * Sends files one after the other, as many as there is room for, and says in the server's
 * own words what it refused. What each file is, the server decides from its content.
 */
export function useUploader(room: number) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [problems, setProblems] = useState<string[]>([]);
  const send = async (files: File[]): Promise<Attachment[]> => {
    const done: Attachment[] = [];
    const said: string[] = [];
    setBusy(true);
    for (const file of files) {
      if (done.length >= room) {
        said.push(t("desk.file.tooMany", { max: room }));
        break;
      }
      const bad = fileProblem(file);
      if (bad) {
        said.push(`${file.name}: ${t(`desk.file.${bad}`)}`);
        continue;
      }
      try {
        done.push(await deskApi.upload(file));
      } catch (e) {
        said.push(`${file.name}: ${e instanceof ApiError && e.detail ? e.detail : t("desk.file.failed")}`);
      }
    }
    setProblems(said);
    setBusy(false);
    return done;
  };
  return { send, busy, problems, clear: () => setProblems([]) };
}

/** The problems of an upload, announced when they appear. */
export function Problems({ id, problems }: { id: string; problems: string[] }) {
  return (
    <div id={id} role="alert">
      {problems.map((p) => (
        <p key={p} className="field-error">
          {p}
        </p>
      ))}
    </div>
  );
}

/**
 * A file question: pick files or drop them. The answer is the list of the uploads' identifiers;
 * what was sent and not used is purged by the server after a day.
 */
export function FileField({
  field,
  value,
  error,
  onChange,
}: {
  field: Field;
  value: string[] | undefined;
  error?: string;
  onChange: (ids: string[]) => void;
}) {
  const { t, number } = useI18n();
  const text = useText();
  const ids = value ?? [];
  const max = field.max_files ?? 1;
  const [known, setKnown] = useState<Record<string, Attachment>>({});
  const up = useUploader(max - ids.length);
  const input = useRef<HTMLInputElement>(null);
  const id = `f-${field.key}`;
  const help = text(field.help);
  const described = [describedBy(id, help, error, field.share_with_provider), `${id}-rules`, up.problems.length > 0 ? `${id}-problems` : ""]
    .filter(Boolean)
    .join(" ");

  const take = async (files: File[]) => {
    const got = await up.send(files);
    setKnown((k) => ({ ...k, ...Object.fromEntries(got.map((a) => [a.id, a])) }));
    if (got.length > 0) onChange([...ids, ...got.map((a) => a.id)]);
    if (input.current) input.current.value = "";
  };
  const drop = (e: DragEvent) => {
    e.preventDefault();
    void take(Array.from(e.dataTransfer.files));
  };

  return (
    <FieldShell id={id} label={text(field.label, field.key)} help={help} error={error} required={field.required} shared={field.share_with_provider}>
      <div className="portal-dropzone" onDragOver={(e) => e.preventDefault()} onDrop={drop}>
        <p id={`${id}-rules`} className="hint">
          {max > 1 ? t("desk.file.dropMany", { max: number(max) }) : t("desk.file.dropOne")} {t("desk.file.rules")}
        </p>
        <input
          ref={input}
          id={id}
          name={field.key}
          type="file"
          multiple={max > 1}
          accept=".pdf,.png,.jpg,.jpeg,.txt,application/pdf,image/png,image/jpeg,text/plain"
          disabled={up.busy || ids.length >= max}
          aria-invalid={error ? true : undefined}
          aria-describedby={described}
          onChange={(e) => void take(Array.from(e.target.files ?? []))}
        />
      </div>
      <p role="status" className="hint">
        {up.busy ? t("desk.file.sending") : ""}
      </p>
      {up.problems.length > 0 ? <Problems id={`${id}-problems`} problems={up.problems} /> : null}
      {ids.length > 0 ? (
        <ul className="portal-files">
          {ids.map((i) => (
            <li key={i}>
              <span>{known[i]?.name ?? i}</span>
              {known[i] ? <span className="hint"> {sizeOf(known[i].size, number)}</span> : null}{" "}
              <button
                type="button"
                onClick={() => {
                  onChange(ids.filter((x) => x !== i));
                  up.clear();
                }}
              >
                {t("desk.file.remove")}
                <span className="sr-only"> {known[i]?.name}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </FieldShell>
  );
}
