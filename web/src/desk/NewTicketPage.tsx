import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../api/client";
import { Async, ErrorBox } from "../components/Async";
import { useI18n } from "../i18n";
import { usePageTitle } from "../usePageTitle";
import { deskApi, type Filing, type TypeDetail } from "./api";
import { ApprovalPlan } from "./ApprovalPlan";
import { BeneficiaryFields } from "./BeneficiaryFields";
import { answers, beneficiary, ME, type Values, type Who } from "./form";
import { FormRenderer } from "./FormRenderer";
import { useText } from "./text";

const ADDRESS = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;

export function NewTicketPage() {
  const { type = "" } = useParams();
  const { t } = useI18n();
  const query = useQuery({ queryKey: ["desk", "types", type], queryFn: ({ signal }) => deskApi.type(type, signal) });
  return (
    <>
      <p>
        <Link to="/portal">{t("desk.form.backToCatalogue")}</Link>
      </p>
      <Async query={query}>{(detail) => <RequestForm key={detail.key} type={detail} />}</Async>
    </>
  );
}

function RequestForm({ type }: { type: TypeDetail }) {
  const { t } = useI18n();
  const text = useText();
  const navigate = useNavigate();
  const client = useQueryClient();
  const title = text(type.title, type.key);
  usePageTitle(title);

  const [values, setValues] = useState<Values>({});
  const [who, setWho] = useState<Who>(() => (type.may_file ? ME : { ...ME, kind: "colleague" }));
  // One key per filing: a repeated click, or a retry after a lost answer, files once.
  const [key, setKey] = useState(() => crypto.randomUUID());
  const [errors, setErrors] = useState<{ field: string; message: string }[]>([]);
  const summary = useRef<HTMLDivElement>(null);
  const plan = useRef<HTMLDivElement>(null);

  const refused = (e: unknown) => {
    if (e instanceof ApiError) {
      setErrors(e.fields);
      if (e.type === "urn:trica:problem:idempotency-reuse") setKey(crypto.randomUUID());
    }
  };
  const preview = useMutation({ mutationFn: deskApi.preview, onError: refused });
  const file = useMutation({
    mutationFn: deskApi.file,
    onError: refused,
    onSuccess: (ticket) => {
      void client.invalidateQueries({ queryKey: ["desk", "tickets"] });
      client.setQueryData(["desk", "ticket", ticket.key], ticket);
      void navigate(`/portal/tickets/${ticket.key}`, { state: { filed: true } });
    },
  });

  useEffect(() => {
    if (errors.length > 0) summary.current?.focus();
  }, [errors]);
  useEffect(() => {
    if (preview.data) plan.current?.querySelector<HTMLElement>("h2")?.focus();
  }, [preview.data]);

  // What was previewed no longer describes a form that changed.
  const changed = () => {
    preview.reset();
    file.reset();
  };

  const submission = (): Filing | null => {
    const filled = answers(type.fields, values);
    if (filled.invalid.length > 0) {
      setErrors(filled.invalid.map((field) => ({ field, message: t("desk.form.notANumber") })));
      return null;
    }
    setErrors([]);
    return { type: type.key, answers: filled.answers, for: beneficiary(who) };
  };

  const review = (e: FormEvent) => {
    e.preventDefault();
    const filing = submission();
    if (filing) preview.mutate(filing);
  };
  const send = () => {
    const filing = submission();
    if (filing) file.mutate({ ...filing, idempotency_key: key });
  };

  // Whose devices an object field offers: the caller's, a colleague's once their address is complete, nobody's for somebody who has not arrived.
  const person = who.kind === "me" ? undefined : who.kind === "colleague" && ADDRESS.test(who.email.trim()) ? who.email.trim().toLowerCase() : null;
  const byField = Object.fromEntries(errors.map((e) => [e.field, e.message]));
  const labelOf = (field: string) => {
    const f = type.fields.find((x) => x.key === field);
    if (f) return text(f.label, f.key);
    return field.startsWith("for") ? t("desk.for.title") : field;
  };
  const anchor = (field: string) => (field.startsWith("for") ? `#${field === "for" ? "for" : field.replace("for.", "for-")}` : `#f-${field}`);
  const failure = preview.error ?? file.error;

  return (
    <>
      <h1>{title}</h1>
      {text(type.description) ? <p className="lead">{text(type.description)}</p> : null}
      {errors.length > 0 ? (
        <div role="alert" className="notice notice-error" ref={summary} tabIndex={-1}>
          <p>
            <strong>{t("desk.form.errors")}</strong>
          </p>
          <ul>
            {errors.map((e) => (
              <li key={e.field}>
                <a
                  href={anchor(e.field)}
                  onClick={(ev) => {
                    ev.preventDefault();
                    document.getElementById(anchor(e.field).slice(1))?.focus();
                  }}
                >
                  {labelOf(e.field)}
                </a>
                : {e.message}
              </li>
            ))}
          </ul>
        </div>
      ) : failure ? (
        <ErrorBox error={failure} />
      ) : null}
      <form onSubmit={review} noValidate>
        {type.may_file_for_others ? (
          <BeneficiaryFields
            type={type.key}
            who={who}
            mayBeMe={type.may_file}
            errors={byField}
            onChange={(next) => {
              setWho(next);
              changed();
            }}
          />
        ) : null}
        <FormRenderer
          type={type.key}
          person={person}
          fields={type.fields}
          values={values}
          errors={byField}
          onChange={(field, value) => {
            setValues((v) => ({ ...v, [field]: value }));
            changed();
          }}
        />
        <button type="submit" className={preview.data ? undefined : "primary"} disabled={preview.isPending}>
          {t("desk.form.review")}
        </button>
      </form>
      <div ref={plan}>
        {preview.data ? (
          <>
            <ApprovalPlan preview={preview.data} />
            <button type="button" className="primary" onClick={send} disabled={file.isPending}>
              {t("desk.form.submit")}
            </button>
          </>
        ) : null}
      </div>
    </>
  );
}
