// The answers of a form as the page holds them (strings and ticks), and as the API takes
// them (ADR 0076): a number for number and amount, in cents for an amount; nothing for no
// answer. The server checks them; only what cannot be written as a number is refused here.
import type { Beneficiary, Field } from "./api";

/** What an object field holds: the device chosen, or words; words says the text box is the answer. */
export interface ObjectValue {
  id: string;
  text: string;
  words: boolean;
}

export const NO_OBJECT: ObjectValue = { id: "", text: "", words: false };

export type Value = string | boolean | string[] | ObjectValue;
export type Values = Record<string, Value>;

export const isObject = (v: Value | undefined): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);

export interface Who {
  kind: "me" | "colleague" | "arrival";
  email: string;
  name: string;
  arrival_date: string;
  entity: string;
}

export const ME: Who = { kind: "me", email: "", name: "", arrival_date: "", entity: "" };

/** A whole number as typed, or null. */
function whole(s: string): number | null {
  return /^-?\d{1,15}$/.test(s) ? Number(s) : null;
}

/** An amount as typed ("12", "12.5", "12,50") in cents, or null. */
export function cents(s: string): number | null {
  const m = /^(\d{1,12})(?:[.,](\d{1,2}))?$/.exec(s.replace(/\s/g, ""));
  return m ? Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0")) : null;
}

/** The answers to send, and the keys of the fields whose text is not a number. */
export function answers(fields: Field[], values: Values): { answers: Record<string, unknown>; invalid: string[] } {
  const out: Record<string, unknown> = {};
  const invalid: string[] = [];
  for (const f of fields) {
    const v = values[f.key];
    if (f.kind === "object") {
      if (isObject(v)) {
        if (!v.words && v.id) out[f.key] = { id: v.id };
        else if (v.words && v.text.trim() !== "") out[f.key] = { text: v.text.trim() };
      }
    } else if (f.kind === "boolean") {
      if (v === true || f.required) out[f.key] = v === true;
    } else if (Array.isArray(v)) {
      if (v.length > 0) out[f.key] = v;
    } else if (typeof v === "string" && v.trim() !== "") {
      if (f.kind === "number" || f.kind === "amount") {
        const n = f.kind === "number" ? whole(v.trim()) : cents(v.trim());
        if (n === null) invalid.push(f.key);
        else out[f.key] = n;
      } else out[f.key] = v;
    }
  }
  return { answers: out, invalid };
}

export function beneficiary(who: Who): Beneficiary | undefined {
  if (who.kind === "colleague") return { email: who.email.trim() };
  if (who.kind === "arrival") return { name: who.name.trim(), arrival_date: who.arrival_date, entity: who.entity.trim() };
  return undefined;
}
