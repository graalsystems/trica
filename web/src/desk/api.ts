// The calls of the portal. It calls GET /me and /desk/ only (ADR 0079).
import { request } from "../api/client";
import type { components } from "../api/schema.gen";

type S = components["schemas"];

export type Catalogue = S["DeskCatalogue"];
export type TypeRef = S["DeskTypeRef"];
export type TicketSummary = S["DeskTicketSummary"];
export interface TicketPage {
  items: TicketSummary[];
  total: number;
  limit: number;
  offset: number;
}

export const deskApi = {
  types: (signal?: AbortSignal) => request<Catalogue>("/desk/types", { signal }),
  tickets: (query: { limit: number; offset: number }, signal?: AbortSignal) =>
    request<TicketPage>("/desk/tickets", { query: { scope: "mine", ...query }, signal }),
};
