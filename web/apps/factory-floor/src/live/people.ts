/**
 * Learning who answered at a ticket's approval gate (src/sim/people.ts): the observer's
 * `/api/v1/cells/{ticket}` `approvers`, read once for each ticket a person decided on, and again when
 * a later answer arrives. The live source asks for every `human.approval_recorded` it receives; a
 * pane that names the person asks too (`useApprovers`), for a ticket whose answer came before the
 * history this browser holds.
 */
import { useEffect, useSyncExternalStore } from "react";
import { peopleVersion, setApprovers, subscribePeople } from "../sim/people";
import type { ObserverClient } from "./observer";

/** Tickets asked for, by client: the number of answers known when last asked. */
const asked = new WeakMap<ObserverClient, Map<string, number>>();
const MAX_TICKETS = 2_000;

/**
 * Reads a ticket's approvers unless they were read for at least `answers` answers already. A
 * failed read is asked again next time; nothing is ever guessed.
 */
export function learnApprovers(client: ObserverClient | null | undefined, ticket: string, answers = 1): void {
  if (!client || !ticket || typeof client.cell !== "function") return;
  let per = asked.get(client);
  if (!per) asked.set(client, (per = new Map()));
  const known = per.get(ticket);
  if (known !== undefined && known >= answers) return;
  if (known === undefined && per.size >= MAX_TICKETS) return;
  per.set(ticket, answers);
  let reply: Promise<Awaited<ReturnType<ObserverClient["cell"]>>>;
  try {
    reply = client.cell(ticket);
  } catch {
    per.delete(ticket);
    return;
  }
  reply.then(
    (cell) => {
      if (cell.approvers) setApprovers(ticket, cell.approvers);
    },
    () => {
      if (per.get(ticket) === answers) per.delete(ticket);
    },
  );
}

/** Re-renders when a name arrives; returns the version, for memo keys. */
export function usePeopleVersion(): number {
  return useSyncExternalStore(subscribePeople, peopleVersion, peopleVersion);
}

/** Asks for a ticket's approvers while a view names them (`answers`: how many the scene holds). */
export function useApprovers(client: ObserverClient | null | undefined, ticket: string | null, answers: number): number {
  useEffect(() => {
    if (ticket && answers > 0) learnApprovers(client, ticket, answers);
  }, [client, ticket, answers]);
  return usePeopleVersion();
}
