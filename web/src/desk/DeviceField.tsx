import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { useI18n } from "../i18n";
import { deskApi, type Device, type Field } from "./api";
import { FieldShell, describedBy } from "./FieldShell";
import { NO_OBJECT, type ObjectValue } from "./form";
import { useText } from "./text";

/** A device in words: name, model, operating system and serial number, the ones there are. */
export const deviceWords = (d: Pick<Device, "name" | "model" | "os" | "serial">) =>
  [d.name, d.model, d.os, d.serial].filter(Boolean).join(" · ");

/**
 * An object field: the devices of the person the request is for, to choose among, or the
 * device in words. One device is chosen already; none says so and leaves the text box.
 * person is undefined for the caller, an address for a colleague, and null when nobody the
 * inventory could know is chosen yet.
 */
export function DeviceField({
  type,
  field,
  person,
  value,
  error,
  onChange,
}: {
  type: string;
  field: Field;
  person?: string | null;
  value: ObjectValue;
  error?: string;
  onChange: (v: ObjectValue) => void;
}) {
  const { t } = useI18n();
  const text = useText();
  const id = `f-${field.key}`;
  const asked = person !== null;
  const devices = useQuery({
    queryKey: ["desk", "options", type, field.key, person ?? ""],
    queryFn: ({ signal }) => deskApi.options(type, field.key, person ?? undefined, signal),
    enabled: asked,
    retry: false,
  });
  const items = asked && devices.data ? devices.data.items : [];

  // Another person has other devices: what was chosen is emptied.
  const before = useRef(person);
  const autoChosen = useRef(false);
  useEffect(() => {
    if (before.current === person) return;
    before.current = person;
    autoChosen.current = false;
    onChange(NO_OBJECT);
  });
  // One device is the answer until the person says otherwise.
  useEffect(() => {
    const only = items.length === 1 ? items[0] : undefined;
    if (only && !autoChosen.current && !value.id && !value.words) {
      autoChosen.current = true;
      onChange({ id: only.id, text: "", words: false });
    }
  });

  const failed = asked && devices.isError;
  const listed = items.length > 0;
  const words = !listed || value.words;
  const note = !asked ? t("desk.object.pickColleague") : failed ? t("desk.object.error") : devices.isPending ? t("desk.object.loading") : !listed ? t(person ? "desk.object.noneOther" : "desk.object.none") : "";
  const shell = { id, label: text(field.label, field.key), help: text(field.help), error, required: field.required, shared: field.share_with_provider };
  const described = describedBy(id, shell.help, error, field.share_with_provider);
  const boxId = listed ? `${id}-words` : id;
  const box = (
    <>
      <label htmlFor={boxId} className={listed ? undefined : "sr-only"}>
        {t("desk.object.wordsLabel")}
      </label>
      <input
        id={boxId}
        name={`${field.key}-words`}
        type="text"
        maxLength={500}
        autoComplete="off"
        value={value.text}
        aria-invalid={error ? true : undefined}
        aria-describedby={described}
        onChange={(e) => onChange({ id: "", text: e.target.value, words: true })}
      />
    </>
  );
  return (
    <FieldShell {...shell} group>
      {note ? (
        <p className="hint" role="status">
          {note}
        </p>
      ) : null}
      {listed ? (
        <ul className="portal-choices">
          {items.map((d, i) => (
            <li key={d.id}>
              <label className="portal-choice">
                <input
                  type="radio"
                  id={i === 0 ? id : undefined}
                  name={field.key}
                  value={d.id}
                  checked={!value.words && value.id === d.id}
                  aria-describedby={described}
                  onChange={() => onChange({ id: d.id, text: "", words: false })}
                />
                <span>{deviceWords(d)}</span>
              </label>
            </li>
          ))}
          <li>
            <label className="portal-choice">
              <input
                type="radio"
                name={field.key}
                value=""
                checked={value.words}
                aria-describedby={described}
                onChange={() => onChange({ id: "", text: value.text, words: true })}
              />
              <span>{t("desk.object.words")}</span>
            </label>
          </li>
        </ul>
      ) : null}
      {words ? box : null}
    </FieldShell>
  );
}
