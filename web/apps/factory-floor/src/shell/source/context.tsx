/**
 * What the shell knows about where its scenes come from, beyond the store: why this source was
 * chosen, whether an observer answered, and how to switch to
 * another source (a new store; the URL keeps the choice). Provided by App.tsx. The store's own
 * `source` and every scene's `provenance` remain the authority for labelling what is drawn.
 */
import { createContext, useContext, useMemo } from "react";
import type { SourceChoice } from "./boot";
import type { ObserverClient } from "../../live";

export type ObserverPresence = "answered" | "none" | "no-session";

export interface SourceInfo {
  /** What the person asked for (URL or menu), before the observer answered. */
  readonly requested: SourceChoice | null;
  /** Whether an observer answered at start-up (and, live, whether it still knows this browser). */
  readonly observer: ObserverPresence;
  /** A sentence the shell shows when the source is not what the page would normally show. */
  readonly notice: string | null;
  /** The observer's project folder name, when it said. */
  readonly project: string | null;
  /** Switch to another source: a new store; selection and view carry over through the address. */
  readonly switchTo: (choice: SourceChoice) => void;
  /** The observer's client when one answered (reads its evidence catalog); null for the simulation. */
  readonly client?: ObserverClient | null;
  /**
   * What a person can do here (M23, the session's capabilities): record a decision on a ticket in "Needs you", and
   * stop the Factory. Both false for the Simulation and wherever the observer cannot reach MACH's program.
   */
  readonly can?: { readonly decide: boolean; readonly stop: boolean; readonly stopFloor?: boolean };
  /** Called once the observer accepted "Stop the Factory Floor": the app shows its stopped page. */
  readonly floorStopped?: () => void;
}

export const CANNOT = { decide: false, stop: false, stopFloor: false } as const;

const FALLBACK: SourceInfo = {
  requested: null,
  observer: "none",
  notice: null,
  project: null,
  switchTo: () => undefined,
  client: null,
  can: CANNOT,
};

export const SourceContext = createContext<SourceInfo>(FALLBACK);

export function useSource(): SourceInfo {
  return useContext(SourceContext);
}

/** The value for the provider, stable while its parts are. */
export function useSourceInfo(info: SourceInfo): SourceInfo {
  const { requested, observer, notice, project, switchTo, client = null, floorStopped } = info;
  const decide = info.can?.decide === true;
  const stop = info.can?.stop === true;
  const stopFloor = info.can?.stopFloor === true;
  return useMemo(
    () => ({ requested, observer, notice, project, switchTo, client, can: { decide, stop, stopFloor }, ...(floorStopped ? { floorStopped } : {}) }),
    [requested, observer, notice, project, switchTo, client, decide, stop, stopFloor, floorStopped],
  );
}
