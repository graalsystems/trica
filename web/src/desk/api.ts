// The calls of the portal. It calls GET /me and /desk/ only (ADR 0079).
import { request } from "../api/client";
import type { components } from "../api/schema.gen";

type S = components["schemas"];

export type Catalogue = S["DeskCatalogue"];
export type TypeRef = S["DeskTypeRef"];
export type TicketSummary = S["DeskTicketSummary"];
export type TypeDetail = S["DeskType"];
export type Field = S["DeskField"];
export type Filing = S["DeskFiling"];
export type Beneficiary = S["DeskBeneficiary"];
export type Preview = S["DeskPreview"];
export type Ticket = S["DeskTicket"];
export type Approval = S["DeskApproval"];
export type Answer = S["DeskAnswer"];
export type Inbox = S["DeskInbox"];
export type CommentInput = S["DeskCommentInput"];
export type Decision = S["DeskDecision"];
export type Task = S["DeskTask"];
export type Work = S["DeskWork"];
export type Handoff = S["DeskHandoff"];
export type Attachment = S["DeskAttachment"];
export interface TicketPage {
  items: TicketSummary[];
  total: number;
  limit: number;
  offset: number;
}

const at = (ref: string) => `/desk/tickets/${encodeURIComponent(ref)}`;
const atTask = (ref: string, task: string) => `${at(ref)}/tasks/${encodeURIComponent(task)}`;

export const deskApi = {
  types: (signal?: AbortSignal) => request<Catalogue>("/desk/types", { signal }),
  type: (key: string, signal?: AbortSignal) => request<TypeDetail>(`/desk/types/${encodeURIComponent(key)}`, { signal }),
  preview: (filing: Filing) => request<Preview>("/desk/tickets/preview", { method: "POST", body: filing }),
  file: (filing: Filing) => request<Ticket>("/desk/tickets", { method: "POST", body: filing }),
  ticket: (ref: string, signal?: AbortSignal) => request<Ticket>(at(ref), { signal }),
  comment: (ref: string, comment: CommentInput) => request<S["DeskComment"]>(`${at(ref)}/comments`, { method: "POST", body: comment }),
  /** The bytes themselves: what the file is, is decided by the server from its content. */
  upload: (file: File) =>
    request<Attachment>("/desk/attachments", { method: "POST", query: { name: file.name }, raw: { body: file, type: "application/octet-stream" } }),
  attach: (ref: string, uploads: string[]) => request<Ticket>(`${at(ref)}/attachments`, { method: "POST", body: { uploads } }),
  download: (ref: string, attachment: string) =>
    request<Blob>(`${at(ref)}/attachments/${encodeURIComponent(attachment)}`, { blob: true }),
  cancel: (ref: string) => request<Ticket>(`${at(ref)}/cancel`, { method: "POST" }),
  approvals: (signal?: AbortSignal) => request<Inbox>("/desk/approvals", { signal }),
  decide: (ref: string, approval: string, decision: Decision) =>
    request<Ticket>(`${at(ref)}/approvals/${encodeURIComponent(approval)}/decision`, { method: "POST", body: decision }),
  tasks: (signal?: AbortSignal) => request<S["DeskQueue"]>("/desk/tasks", { signal }),
  handoff: (ref: string, task: string, signal?: AbortSignal) => request<Handoff>(`${atTask(ref, task)}/handoff`, { signal }),
  send: (ref: string, task: string, send: S["DeskSend"]) => request<Ticket>(`${atTask(ref, task)}/send`, { method: "POST", body: send }),
  reference: (ref: string, task: string, reference: S["DeskReference"]) =>
    request<Ticket>(`${atTask(ref, task)}/reference`, { method: "PUT", body: reference }),
  complete: (ref: string, task: string, completion: S["DeskCompletion"]) =>
    request<Ticket>(`${atTask(ref, task)}/complete`, { method: "POST", body: completion }),
  reopen: (ref: string, turn: S["DeskTurn"]) => request<Ticket>(`${at(ref)}/reopen`, { method: "POST", body: turn }),
  resolve: (ref: string, turn: S["DeskTurn"]) => request<Ticket>(`${at(ref)}/resolve`, { method: "POST", body: turn }),
  tickets: (query: { limit: number; offset: number }, signal?: AbortSignal) =>
    request<TicketPage>("/desk/tickets", { query: { scope: "mine", ...query }, signal }),
};
