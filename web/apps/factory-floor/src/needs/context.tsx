/**
 * "Needs you" for the whole shell (design M23 4.2): MACH's own list, read from the observer and read again
 * when the event stream brings a new record, what each decision made in this page answered, the person's
 * name (kept in this browser), and the two acts: a decision and the stop. Provided by the Shell; the Line's
 * strip and side panel and the top bar read it.
 *
 * Only on the Live Factory, and only where the observer can reach MACH's program (`can.decide`): otherwise
 * `enabled` is false, nothing is fetched, and the page shows the commands to copy as before. In the
 * Simulation nothing can be decided: the controls are absent.
 */
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useSceneStore, useStore } from "../scene";
import { machAnswersVersion, setMachAnswers, setMachParked } from "../sim";
import { useSource } from "../shell/source/context";
import { ObserverError, type DecisionBody } from "../live/observer";
import { RETRY_MS, loadName, machListOf, machParkedListOf, readDecided, readNeeds, saveName, type Decided, type NeedsList, type NeedTicket } from "./model";

/** A decision made here that waits while another decision on the project is recorded: the page asks again by itself. */
export interface Waiting {
  readonly option: string;
  /** When it started waiting (ms). */
  readonly since: number;
}

/** What one decision made here answered: shown in its row until the event stream has caught up. */
export interface Outcome {
  readonly decided: Decided | null;
  /** MACH's refusal, or why the observer could not record it, as it came. */
  readonly refusal: string | null;
  /** How many records the page held when it was answered: the outcome stays until a later record is read. */
  readonly logSize: number;
  /** When it was answered (ms): it stays at least OUTCOME_MS, so a record that has nothing to do with it cannot hide it at once. */
  readonly at: number;
}

/** The least time a decision's answer stays in its row. */
export const OUTCOME_MS = 60_000;

/** `stopped`: the person stopped waiting for another decision to finish; nothing was recorded and nothing is said as an error. */
export type ActResult = { readonly ok: true; readonly decided: Decided } | { readonly ok: false; readonly message: string; readonly stopped?: true };

export interface NeedsState {
  readonly enabled: boolean;
  readonly canStop: boolean;
  /** Null until read (and when not enabled). */
  readonly list: NeedsList | null;
  readonly error: string | null;
  readonly outcomes: Readonly<Record<string, Outcome>>;
  /** Decisions made here that wait for another decision on the project to finish, by ticket. */
  readonly waiting: Readonly<Record<string, Waiting>>;
  readonly name: string;
  setName(name: string): void;
  find(ticket: string | null): NeedTicket | null;
  /** 0.51.0: a ticket that landed and can still be sent back with a review (MACH's `landed`), for its inspector only; never in "Needs you". */
  landed(ticket: string | null): NeedTicket | null;
  /** Records one decision. While another decision on the project is being recorded it waits and asks again, until it is recorded or `stopWaiting`. */
  decide(ticket: string, option: string, body: DecisionBody): Promise<ActResult>;
  stopWaiting(ticket: string): void;
  stop(): Promise<{ readonly ok: true; readonly note: string | null } | { readonly ok: false; readonly message: string }>;
}

const OFF: NeedsState = {
  enabled: false,
  canStop: false,
  list: null,
  error: null,
  outcomes: {},
  waiting: {},
  name: "",
  setName: () => undefined,
  find: () => null,
  landed: () => null,
  decide: async () => ({ ok: false, message: "Decisions cannot be recorded here." }),
  stopWaiting: () => undefined,
  stop: async () => ({ ok: false, message: "The Factory cannot be stopped from here." }),
};

const NeedsContext = createContext<NeedsState>(OFF);

export function useNeeds(): NeedsState {
  return useContext(NeedsContext);
}

const browserStorage = (): Storage | null => {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
};

const words = (error: unknown): string => (error instanceof ObserverError || error instanceof Error ? error.message : "The observer did not answer.");

/** Re-read at most this often while records arrive, and at least this often when none do. */
const SETTLE_MS = 1500;
const EVERY_MS = 30_000;

export function NeedsProvider({ children }: { children: ReactNode }) {
  const { client, can } = useSource();
  const source = useSceneStore((s) => s.source);
  const logSize = useSceneStore((s) => s.log.size());
  const enabled = source === "live" && can?.decide === true && !!client?.needs && !!client.decide;
  const canStop = source === "live" && can?.stop === true && !!client?.stopFactory;
  const [list, setList] = useState<NeedsList | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({});
  const [name, setNameState] = useState(() => loadName(browserStorage()));
  const sizeRef = useRef(logSize);
  useEffect(() => {
    sizeRef.current = logSize;
  }, [logSize]);
  // MACH's list, for the one reading of where each ticket is (sim/now.ts): every view re-reads it when it changes.
  const store = useStore();
  const notified = useRef(machAnswersVersion());
  useEffect(() => {
    setMachAnswers(enabled ? machListOf(list) : null);
    setMachParked(enabled ? machParkedListOf(list) : null);
    if (machAnswersVersion() !== notified.current) {
      notified.current = machAnswersVersion();
      store.logChanged();
    }
  }, [enabled, list, store]);

  const read = useCallback(
    async (signal?: AbortSignal) => {
      if (!enabled || !client?.needs) return;
      try {
        const data = await client.needs(signal);
        if (signal?.aborted) return;
        const next = readNeeds(data);
        // Before the list is set, so every view that renders with it reads it (sim/now.ts).
        setMachAnswers(machListOf(next));
        setMachParked(machParkedListOf(next));
        setList(next);
        setError(null);
        // An outcome stays until a record that came after it has been read with the list.
        const now = sizeRef.current;
        setOutcomes((prev) => {
          const next: Record<string, Outcome> = {};
          const wall = Date.now();
          for (const [t, o] of Object.entries(prev)) if (o.logSize >= now || wall - o.at < OUTCOME_MS) next[t] = o;
          return Object.keys(next).length === Object.keys(prev).length ? prev : next;
        });
      } catch (e) {
        if (signal?.aborted) return;
        setError(words(e));
      }
    },
    [enabled, client],
  );

  // Read when enabled, again shortly after new records (settled), and on a slow timer.
  useEffect(() => {
    if (!enabled) return;
    const ctl = new AbortController();
    const t = window.setTimeout(() => void read(ctl.signal), list ? SETTLE_MS : 0);
    return () => {
      window.clearTimeout(t);
      ctl.abort();
    };
  }, [enabled, read, logSize]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!enabled) return;
    const t = window.setInterval(() => void read(), EVERY_MS);
    return () => window.clearInterval(t);
  }, [enabled, read]);

  const setName = useCallback((v: string) => {
    setNameState(v);
    saveName(browserStorage(), v);
  }, []);

  const [waiting, setWaiting] = useState<Record<string, Waiting>>({});
  // One flag per ticket's waiting decision: set when the person stops waiting.
  const stops = useRef<Record<string, { stopped: boolean }>>({});
  const endWait = useCallback((ticket: string) => {
    setWaiting((prev) => {
      if (!(ticket in prev)) return prev;
      const next = { ...prev };
      delete next[ticket];
      return next;
    });
  }, []);

  const decide = useCallback(
    async (ticket: string, option: string, body: DecisionBody): Promise<ActResult> => {
      if (!enabled || !client?.decide) return { ok: false, message: "Decisions cannot be recorded here." };
      const flag = { stopped: false };
      stops.current[ticket] = flag;
      const since = Date.now();
      try {
        for (;;) {
          try {
            const decided = readDecided(await client.decide(ticket, option, body));
            setOutcomes((prev) => ({ ...prev, [ticket]: { decided, refusal: null, logSize: sizeRef.current, at: Date.now() } }));
            void read();
            return { ok: true, decided };
          } catch (e) {
            // Another decision on this project is being recorded: not a refusal. Wait, say so, and ask again.
            if (e instanceof ObserverError && e.kind === "conflict" && !flag.stopped) {
              setWaiting((prev) => (prev[ticket]?.option === option ? prev : { ...prev, [ticket]: { option, since } }));
              await new Promise((resolve) => window.setTimeout(resolve, RETRY_MS));
              if (!flag.stopped) continue;
            }
            if (flag.stopped) return { ok: false, message: "", stopped: true };
            const message = words(e);
            setOutcomes((prev) => ({ ...prev, [ticket]: { decided: null, refusal: message, logSize: sizeRef.current, at: Date.now() } }));
            return { ok: false, message };
          }
        }
      } finally {
        if (stops.current[ticket] === flag) delete stops.current[ticket];
        endWait(ticket);
      }
    },
    [enabled, client, read, endWait],
  );

  const stopWaiting = useCallback((ticket: string) => {
    const flag = stops.current[ticket];
    if (flag) flag.stopped = true;
  }, []);

  const stop = useCallback(async () => {
    if (!canStop || !client?.stopFactory) return { ok: false as const, message: "The Factory cannot be stopped from here." };
    try {
      const d = await client.stopFactory();
      void read();
      return { ok: true as const, note: typeof d.note === "string" ? d.note : null };
    } catch (e) {
      return { ok: false as const, message: words(e) };
    }
  }, [canStop, client, read]);

  const value = useMemo<NeedsState>(() => {
    if (!enabled && !canStop) return OFF;
    // A parked ticket's decisions (Unpark first) are found as any other's; it is never in "Needs you" (list.tickets).
    const byTicket = new Map([...(list?.parked ?? []), ...(list?.tickets ?? [])].map((t) => [t.ticketId, t]));
    const landedBy = new Map((list?.landed ?? []).map((t) => [t.ticketId, t]));
    return {
      enabled,
      canStop,
      list: enabled ? list : null,
      error: enabled ? error : null,
      outcomes,
      waiting,
      name,
      setName,
      find: (ticket) => (ticket && enabled ? (byTicket.get(ticket) ?? null) : null),
      landed: (ticket) => (ticket && enabled ? (landedBy.get(ticket) ?? null) : null),
      decide,
      stopWaiting,
      stop,
    };
  }, [enabled, canStop, list, error, outcomes, waiting, name, setName, decide, stopWaiting, stop]);
  return <NeedsContext.Provider value={value}>{children}</NeedsContext.Provider>;
}
