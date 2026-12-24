import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { ApiError } from "../api/client";
import type { Ticket } from "./api";

/** Puts the ticket an action answered with on the page, and forgets the lists it may have left. */
export function useTicketUpdate(key: string): (next: Ticket) => void {
  const client = useQueryClient();
  return useCallback(
    (next) => {
      client.setQueryData(["desk", "ticket", key], next);
      for (const list of ["tickets", "approvals", "tasks"]) void client.invalidateQueries({ queryKey: ["desk", list] });
    },
    [client, key],
  );
}

/** After a conflict the ticket on the page is out of date: read it again. */
export function useStaleTicket(key: string): (error: unknown) => void {
  const client = useQueryClient();
  return useCallback(
    (error) => {
      if (error instanceof ApiError && error.status === 409) void client.invalidateQueries({ queryKey: ["desk", "ticket", key] });
    },
    [client, key],
  );
}
