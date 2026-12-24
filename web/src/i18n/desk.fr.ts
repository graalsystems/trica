// French messages of the service desk, spread into fr.ts. Same keys as desk.en.ts.
import type { deskEn } from "./desk.en";

export const deskFr: Record<keyof typeof deskEn, string> = {
  "desk.name": "Assistance",
  "desk.nav.group": "Support",
  "desk.nav.new": "Nouvelle demande",
  "desk.nav.console": "Console",
  "desk.back": "Retour à l’assistance",
  "desk.login.intro": "Connectez-vous avec votre compte pour déposer une demande et la suivre.",
  "desk.login.rejected": "Votre session n’est plus acceptée. Reconnectez-vous.",
  "desk.noRights.title": "Aucun accès à l’assistance",
  "desk.noRights.body": "Vous êtes connecté, mais votre compte n’a pas le droit d’utiliser l’assistance. Demandez l’accès à un administrateur.",
  "desk.nav.mine": "Mes demandes",
  "desk.catalogue.empty": "Vous ne pouvez encore rien demander.",
  "desk.catalogue.othersOnly": "Uniquement pour quelqu’un d’autre.",
  "desk.tickets.empty": "Vous n’avez pas encore de demande.",
  "desk.tickets.updated": "Mise à jour",
  "desk.state.awaiting_approval": "En attente d’accord",
  "desk.state.open": "Ouverte",
  "desk.state.in_progress": "En cours",
  "desk.state.on_hold": "En pause",
  "desk.state.resolved": "Résolue",
  "desk.state.closed": "Close",
  "desk.state.rejected": "Refusée",
  "desk.state.cancelled": "Annulée",
};
