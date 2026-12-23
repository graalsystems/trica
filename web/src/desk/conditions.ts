// The closed condition language of the desk definitions (ADR 0074), evaluated in the
// browser exactly as the server does (internal/desk/eval.go). The vectors of
// internal/desk/testdata/conditions.json keep the two identical.

export type Scalar = string | boolean | number;

export type Condition =
  | { equals: Record<string, Scalar> }
  | { in: Record<string, Scalar[]> }
  | { not_in: Record<string, Scalar[]> }
  | { has_tag: Record<string, string> }
  | { present: string }
  | { lt: Record<string, number> }
  | { lte: Record<string, number> }
  | { gt: Record<string, number> }
  | { gte: Record<string, number> }
  | { all: Condition[] }
  | { any: Condition[] };

export interface Answers {
  /** The answers of the form by field key, plus the amount of the request under "amount". */
  values: Record<string, unknown>;
  /** By field key, the tags of the chosen items or options. */
  tags?: Record<string, string[]>;
}

// Only what the form itself holds is an answer: never a property every object has.
function own<T>(record: Record<string, T> | undefined, key: string): T | undefined {
  return record && Object.hasOwn(record, key) ? record[key] : undefined;
}

function entry<T>(record: Record<string, T>): [string, T] {
  const [first] = Object.entries(record);
  if (!first) throw new Error("condition: no field");
  return first;
}

// An answer of a multiple choice matches when one of its values does.
function matches(answer: unknown, wanted: Scalar[]): boolean {
  if (Array.isArray(answer)) return answer.some((a) => matches(a, wanted));
  return wanted.some((w) => w === answer);
}

function compare(answer: unknown, holds: (n: number) => boolean): boolean {
  return typeof answer === "number" && Number.isSafeInteger(answer) && holds(answer);
}

/** Says whether the condition is true of the answers. A missing answer makes a test false,
 * and not_in the negation of in. An operator outside the language throws. */
export function holds(condition: Condition, answers: Answers): boolean {
  const value = (field: string) => own(answers.values, field);
  if ("all" in condition) return condition.all.every((c) => holds(c, answers));
  if ("any" in condition) return condition.any.some((c) => holds(c, answers));
  if ("present" in condition) {
    const v = value(condition.present);
    if (Array.isArray(v)) return v.length > 0;
    return v !== undefined && v !== null && v !== "";
  }
  if ("equals" in condition) {
    const [field, want] = entry(condition.equals);
    return matches(value(field), [want]);
  }
  if ("in" in condition) {
    const [field, wanted] = entry(condition.in);
    return matches(value(field), wanted);
  }
  if ("not_in" in condition) {
    const [field, wanted] = entry(condition.not_in);
    return !matches(value(field), wanted);
  }
  if ("has_tag" in condition) {
    const [field, tag] = entry(condition.has_tag);
    return own(answers.tags, field)?.includes(tag) ?? false;
  }
  if ("lt" in condition) {
    const [field, bound] = entry(condition.lt);
    return compare(value(field), (n) => n < bound);
  }
  if ("lte" in condition) {
    const [field, bound] = entry(condition.lte);
    return compare(value(field), (n) => n <= bound);
  }
  if ("gt" in condition) {
    const [field, bound] = entry(condition.gt);
    return compare(value(field), (n) => n > bound);
  }
  if ("gte" in condition) {
    const [field, bound] = entry(condition.gte);
    return compare(value(field), (n) => n >= bound);
  }
  throw new Error(`condition: unknown operator ${Object.keys(condition).join(", ")}`);
}
