import { Route, Routes } from "react-router";
import { useCan } from "../hooks";
import { PortalLayout } from "./PortalLayout";
import { CataloguePage } from "./CataloguePage";
import { ApprovalsPage } from "./ApprovalsPage";
import { NewTicketPage } from "./NewTicketPage";
import { NoRightsPage } from "./NoRightsPage";
import { PortalNotFoundPage } from "./PortalNotFoundPage";
import { TicketPage } from "./TicketPage";
import { TicketsPage } from "./TicketsPage";
import { WorkPage } from "./WorkPage";
import "../styles/portal.css";

/**
 * The portal of the service desk, at /portal. It is what the portal listener serves
 * (ADR 0079), so it calls GET /me, /ui-config.json and /desk/ and nothing else.
 */
export function PortalShell() {
  if (!useCan("desk.use")) return <NoRightsPage />;
  return (
    <Routes>
      <Route element={<PortalLayout />}>
        <Route index element={<CataloguePage />} />
        <Route path="new/:type" element={<NewTicketPage />} />
        <Route path="tickets" element={<TicketsPage />} />
        <Route path="tickets/:key" element={<TicketPage />} />
        <Route path="approvals" element={<ApprovalsPage />} />
        <Route path="work" element={<WorkPage />} />
        <Route path="*" element={<PortalNotFoundPage />} />
      </Route>
    </Routes>
  );
}
