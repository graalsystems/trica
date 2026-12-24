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
export interface TicketPage {
  items: TicketSummary[];
  total: number;
  limit: number;
  offset: number;
}

const at = (ref: string) => `/desk/tickets/${encodeURIComponent(ref)}`;

export const deskApi = {
  types: (signal?: AbortSignal) => request<Catalogue>("/desk/types", { signal }),
  type: (key: string, signal?: AbortSignal) => request<TypeDetail>(`/desk/types/${encodeURIComponent(key)}`, { signal }),
  preview: (filing: Filing) => request<Preview>("/desk/tickets/preview", { method: "POST", body: filing }),
  file: (filing: Filing) => request<Ticket>("/desk/tickets", { method: "POST", body: filing }),
  ticket: (ref: string, signal?: AbortSignal) => request<Ticket>(at(ref), { signal }),
  comment: (ref: string, comment: CommentInput) => request<S["DeskComment"]>(`${at(ref)}/comments`, { method: "POST", body: comment }),
  cancel: (ref: string) => request<Ticket>(`${at(ref)}/cancel`, { method: "POST" }),
  approvals: (signal?: AbortSignal) => request<Inbox>("/desk/approvals", { signal }),
  decide: (ref: string, approval: string, decision: Decision) =>
    request<Ticket>(`${at(ref)}/approvals/${encodeURIComponent(approval)}/decision`, { method: "POST", body: decision }),
  tickets: (query: { limit: number; offset: number }, signal?: AbortSignal) =>
    request<TicketPage>("/desk/tickets", { query: { scope: "mine", ...query }, signal }),
};
