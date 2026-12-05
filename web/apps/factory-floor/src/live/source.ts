/**
 * The live source: connects the observer's stream to one scene log and one store.
 *
 *   session ─► history pages (GET /events?after=<cursor>) ─► SSE /stream?after=<cursor>&schema=3
 *        ▲                                                         │ hello · events · heartbeat
 *        └──── recover: gap (cursor expired) / reset (new epoch) ◄──┘ gap · reset · error
 *
 * - **Durable cursor.** Every event carries `<epoch>.<pos>`; the source resumes from the last one it
 *   applied (`?after=`; an EventSource cannot set Last-Event-ID itself when reopened by hand).
 * - **Batches per frame.** Received events are queued and applied to the log once per animation
 *   frame (contract 14; architecture 7.2), then the store is told once.
 * - **Duplicates and late events** are the log's business: same id is dropped, an earlier `order`
 *   is inserted and the scenes re-derived.
 * - **Bounded start (D17).** A history longer than `liveWindow` events (or one the observer no longer
 *   holds from its beginning) is never fetched whole, and neither is the observer's whole projected
 *   state (`/snapshot`: about 35 MB of JSON at 230,000 events). The source reads the observer's
 *   summaries (`/slices`, `/cells`, `/runs`, `/project`: bounded by how many there are, not
 *   by events), then the newest `liveWindow` events (`/events?after=`), and seeds from the summaries
 *   only what no event of the window touches (its state then held through the window), as a
 *   reconstructed `client.snapshot_applied`; a `client.history_missing` marker says history before
 *   the window is not loaded.
 * - **gap** (the cursor fell below the observer's floor): history between is missing. A
 *   `client.history_missing` marker goes into the log (the scene says partial), then the bounded
 *   start again from the observer's newest window.
 * - **reset** (the index was rebuilt: a new epoch): ids and order are deterministic (contract 6.4),
 *   so history is fetched again (the bounded start for a long history, else from the start of the
 *   new epoch); what is already held de-duplicates.
 * - Neither touches selection, hover, view or camera follow: they live in the store, and the store
 *   keeps them across `logChanged`.
 * - **Staleness.** No message (event or heartbeat) for `staleAfterMs` (default 2.5 heartbeats):
 *   `stale`, with `staleSince` the last confirmed moment. Any message: `live` again.
 * - **Lost observer.** A dropped stream is `reconnecting`; after DISCONNECTED_AFTER failed attempts
 *   in a row it is `disconnected`, still retrying with back-off (1 s doubling to 30 s). The observer
 *   keeps its sessions, its index and its port across a restart, so when it answers again on the
 *   same origin the source resumes from its cursor: nothing is reloaded, nothing applied twice.
 * - **No session.** The observer answered 401: `no-session`, no retry (a new link is needed).
 * - **The Factory's state.** `/factory/status` is read every `statusEveryMs` and handed to the store
 *   (`state.factoryStatus`): enabled, paused, Factory state present, the supervisor's heartbeat,
 *   per-source lag.
 *
 * Wall time only through the injected clock and timers.
 */
import { createSceneLog } from "../sim/log";
import type { SceneLog } from "../sim/log";
import type { ProductDefinitions } from "../sim/model";
import { provenance } from "../sim/provenance";
import type { AnyV3Event, EngineEvent, ObserverSnapshotState } from "../sim/v3";
import { isV3, parseV3 } from "../sim/v3";
import type { Clock } from "../scene/clock";
import type { ConnectionStatus, FactoryStatus } from "../scene/connection";
import { DISCONNECTED_AFTER, INITIAL_CONNECTION } from "../scene/connection";
import type { SceneStore } from "../scene/store";
import { createSceneStore } from "../scene/store";
import type { ObserverClient } from "./observer";
import { ObserverError, parseCursor, timeOf } from "./observer";
import { learnApprovers, learnParked, learnRisk } from "./people";
import { clientEvent } from "./markers";
import { recordSilenceFrom, setRecordSilence } from "../sim/now";

/** The parts of the browser's EventSource the source uses. */
export interface EventSourceLike {
  addEventListener(type: string, listener: (event: { readonly data: string; readonly lastEventId?: string }) => void): void;
  onmessage: ((event: { readonly data: string; readonly lastEventId: string }) => void) | null;
  onerror: ((event: unknown) => void) | null;
  close(): void;
}
export type OpenStream = (url: string) => EventSourceLike;

export interface Timers {
  setTimeout(callback: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
  setInterval(callback: () => void, ms: number): unknown;
  clearInterval(handle: unknown): void;
}

export interface LiveSourceOptions {
  readonly client: ObserverClient;
  readonly openStream: OpenStream;
  readonly log: SceneLog;
  readonly store: SceneStore;
  readonly clock: Clock;
  readonly timers: Timers;
  readonly base?: string;
  /** Silence before `stale` (default: 2.5 x the observer's heartbeat, or 37.5 s). */
  readonly staleAfterMs?: number;
  /** Reconnection back-off: first delay, cap (defaults 1 s, 30 s). */
  readonly retryMs?: number;
  readonly retryCapMs?: number;
  readonly statusEveryMs?: number;
  readonly pageLimit?: number;
  /** A cursor kept from an earlier session (sessionStorage), to resume without reloading. */
  readonly cursor?: string | null;
  /** The observer's settle window, used when a heartbeat carries no watermark (contract 6.5). */
  readonly settleMs?: number;
  /**
   * The most recent events loaded at start (default 20,000). A longer history starts from the
   * observer's summaries and this many events (D17); what is before them is never loaded.
   */
  readonly liveWindow?: number;
  /** The wall clock (Unix ms; the browser passes Date.now): how old the last record is, to tell a Factory gone still (sim/now.ts). Without it, never still. */
  readonly wallClock?: () => number;
}

export interface LiveSource {
  start(): Promise<void>;
  stop(): void;
  /** For tests and the inspector: what the source holds now. */
  status(): ConnectionStatus;
  /** Apply what is queued now, without waiting for a frame (tests). */
  flush(): void;
}

export function createLiveSource(options: LiveSourceOptions): LiveSource {
  const { client, openStream, log, store, clock, timers } = options;
  const base = options.base ?? "/api/v1";
  const pageLimit = options.pageLimit ?? 1000;
  const retryMs = options.retryMs ?? 1000;
  const retryCapMs = options.retryCapMs ?? 30_000;
  const settleMs = options.settleMs ?? 1500;
  let staleAfterMs = options.staleAfterMs ?? 37_500;

  let status: ConnectionStatus = { ...INITIAL_CONNECTION, cursor: options.cursor ?? null };
  let stream: EventSourceLike | null = null;
  let queue: unknown[] = [];
  let frame: number | null = null;
  let lastMessageWall = clock.now();
  let retryTimer: unknown = null;
  let staleTimer: unknown = null;
  let statusTimer: unknown = null;
  let stopped = false;
  let recovering = false;
  let markers = 0;
  let refused = 0;
  /** Answers at the approval gate received, by ticket. */
  const answers = new Map<string, number>();
  const liveWindow = Math.max(1000, options.liveWindow ?? 20_000);

  const publish = (patch: Partial<ConnectionStatus>): void => {
    status = { ...status, ...patch };
    store.setConnection(status);
  };

  const confirmed = (): number => Math.max(status.confirmedAt ?? 0, log.headTime() ?? 0);
  /** The observer answered (a heartbeat): when, by its clock when it says it, else by this browser's ("Connection confirmed"). */
  const heardNow = (at: number | null): { heardAt?: number } => {
    const t = at ?? options.wallClock?.() ?? null;
    return t === null ? {} : { heardAt: Math.max(status.heardAt ?? 0, t) };
  };

  /** The observer's total: its head position, the highest seen (cursors, pages, positions). */
  const seeTotal = (cursorOrPos: string | number | null | undefined): void => {
    const pos = typeof cursorOrPos === "number" ? cursorOrPos : parseCursor(cursorOrPos ?? null)?.pos;
    if (typeof pos === "number" && pos > (status.total ?? 0)) status = { ...status, total: pos };
  };

  /**
   * `streamed`: the events came on the live stream. Only those count as "arrived out of time order":
   * while the history loads, the page itself reads older records after newer ones.
   */
  const apply = (events: readonly EngineEvent[], streamed = false): void => {
    if (refused !== status.refused) publish({ refused });
    if (!events.length) return;
    // The observer's own `late` flag, on events not already held (a re-delivery is not late twice).
    let flagged = 0;
    for (const e of events) if (isV3(e) && e.late && !log.entry(e.id)) flagged += 1;
    for (const e of events) if (isV3(e) && !e.id.startsWith("k:")) seeTotal(e.pos);
    // A person's answer at the approval gate: who it was is read from MACH's record of it (src/live/people.ts).
    const answered: string[] = [];
    for (const e of events) if (isV3(e) && e.type === "human.approval_recorded" && e.ids.ticket_id && !log.entry(e.id)) answered.push(e.ids.ticket_id);
    // 0.37.0: a person parked a ticket or took it up again: who, when and their words are read from its cell.json.
    const parkings: { readonly ticket: string; readonly at: number }[] = [];
    for (const e of events) if (isV3(e) && (e.type === "ticket.parked" || e.type === "ticket.unparked") && e.ids.ticket_id && !log.entry(e.id)) parkings.push({ ticket: e.ids.ticket_id, at: e.time.order_ms });
    // 0.50.0: a ticket set High: why it is High is read from its cell.json.
    const highs: { readonly ticket: string; readonly at: number }[] = [];
    for (const e of events) if (isV3(e) && e.ids.ticket_id && (e.data as { risk?: unknown } | null)?.risk === "High" && !log.entry(e.id)) highs.push({ ticket: e.ids.ticket_id, at: e.time.order_ms });
    const result = log.ingest(events);
    if (result.added) store.logChanged();
    for (const ticket of answered) {
      const n = (answers.get(ticket) ?? 0) + 1;
      answers.set(ticket, n);
      learnApprovers(client, ticket, n);
    }
    for (const p of parkings) learnParked(client, p.ticket, p.at);
    for (const h of highs) learnRisk(client, h.ticket, String(h.at));
    const head = log.headTime();
    publish({
      received: status.received + result.added,
      duplicates: status.duplicates + result.duplicates,
      late: status.late + flagged,
      reordered: status.reordered + (streamed ? result.late : 0),
      held: heldEvents(),
      confirmedAt: head === null ? status.confirmedAt : Math.max(status.confirmedAt ?? 0, head),
    });
  };

  /** Events held now, the client's own markers apart. */
  const heldEvents = (): number => Math.max(0, log.stats().events - log.entries().reduce((n, e) => (e.id.startsWith("k:") ? n + 1 : n), 0));

  const parseAll = (raw: readonly unknown[]): EngineEvent[] => {
    const out: EngineEvent[] = [];
    for (const item of raw) {
      const event = parseV3(typeof item === "string" ? safeJson(item) : item);
      if (event) out.push(event);
      else refused += 1;
    }
    return out;
  };

  const flush = (): void => {
    if (frame !== null) clock.cancel(frame);
    frame = null;
    const batch = queue;
    queue = [];
    apply(parseAll(batch), true);
  };

  const heard = (): void => {
    lastMessageWall = clock.now();
    if (status.state === "stale" || status.state === "connecting" || status.state === "reconnecting" || status.state === "disconnected") publish({ state: "live", staleSince: null, attempts: 0, reason: null });
  };

  const closeStream = (): void => {
    if (stream) {
      stream.onmessage = null;
      stream.onerror = null;
      stream.close();
    }
    stream = null;
  };

  const backfill = async (after: string): Promise<string> => {
    let cursor = after;
    let read = 0;
    const from = parseCursor(after)?.pos ?? 0;
    for (;;) {
      const page = await client.events(cursor, pageLimit);
      seeTotal(page.head);
      apply(parseAll(page.events));
      read += page.events.length;
      // How far the history has loaded, while it is still loading (the words in place of "Connecting").
      if (status.state === "connecting" && page.more) {
        const head = parseCursor(page.head)?.pos ?? null;
        publish({ loading: { read, of: head !== null ? Math.max(read, head - from) : null } });
      }
      if (page.watermark !== null) {
        store.setLiveEdge(page.watermark);
        publish({ watermark: page.watermark });
      }
      cursor = page.next ?? cursor;
      publish({ cursor, generation: page.generation || status.generation });
      if (!page.more) {
        if (status.loading) publish({ loading: null });
        return cursor;
      }
    }
  };

  /**
   * Who answered at the approval gate, for every ticket the loaded history shows a person's answer on:
   * asked of MACH's record once the history is in, so a ticket seeded from the observer's summary (its
   * answer older than the records the page holds) names the person on the Line and the drawing too.
   */
  const learnLoadedApprovers = (): void => {
    for (const cell of Object.values(log.head().cells)) {
      const n = cell.reviews.filter((r) => r.humanApproval || r.humanSentBack).length;
      if (n > 0) learnApprovers(client, cell.ticketId, n);
      // A ticket a person parked: who parked it, when and their words (0.37.0).
      if (cell.parking) learnParked(client, cell.ticketId, cell.parking.at);
      // A High-risk ticket: why it is High (0.50.0).
      if (cell.risk === "High") learnRisk(client, cell.ticketId, "loaded");
    }
  };

  const reconnectLater = (reason: string): void => {
    if (stopped || retryTimer !== null) return;
    const attempts = status.attempts + 1;
    // Not "reconnecting" forever: after a few failures in a row the observer is said to be lost, and
    // the source goes on trying (an observer restarted on the same port is found again).
    publish({ state: attempts > DISCONNECTED_AFTER ? "disconnected" : "reconnecting", attempts, reason, staleSince: status.staleSince ?? confirmed() });
    const delay = Math.min(retryCapMs, retryMs * 2 ** Math.min(10, attempts - 1));
    retryTimer = timers.setTimeout(() => {
      retryTimer = null;
      void connect();
    }, delay);
  };

  const openLive = (): void => {
    closeStream();
    const cursor = status.cursor ?? `${status.generation ?? ""}.0`;
    const es = openStream(`${base}/stream?schema=3&after=${encodeURIComponent(cursor)}`);
    stream = es;
    es.addEventListener("hello", (m) => {
      const d = safeJson(m.data) as Record<string, unknown> | null;
      const beat = typeof d?.heartbeat_ms === "number" ? d.heartbeat_ms : null;
      if (beat && options.staleAfterMs === undefined) staleAfterMs = beat * 2.5;
      if (typeof d?.generation === "string" && status.generation && d.generation !== status.generation) {
        void recover("reset");
        return;
      }
      heard();
    });
    es.onmessage = (m) => {
      heard();
      queue.push(m.data);
      if (m.lastEventId) {
        status = { ...status, cursor: m.lastEventId };
        seeTotal(m.lastEventId);
      }
      if (frame === null) frame = clock.request(() => flush());
    };
    es.addEventListener("heartbeat", (m) => {
      heard();
      const d = (safeJson(m.data) ?? {}) as Record<string, unknown>;
      const at = timeOf(d.at_ms ?? d.at);
      // The heartbeat's time is the observer's clock: the live edge runs on the browser's, corrected by it.
      if (at !== null) store.observeClock(at);
      const watermark = timeOf(d.watermark_ms ?? d.watermark) ?? (at === null ? null : at - settleMs);
      if (watermark !== null) store.setLiveEdge(watermark);
      seeTotal(typeof d.head === "string" ? d.head : null);
      publish({ watermark, sourceLagMs: at !== null && watermark !== null ? Math.max(0, at - watermark) : status.sourceLagMs, confirmedAt: Math.max(confirmed(), watermark ?? 0), ...heardNow(at) });
    });
    es.addEventListener("gap", (m) => {
      const d = (safeJson(m.data) ?? {}) as Record<string, unknown>;
      void recover("expired", typeof d.floor === "string" ? d.floor : null);
    });
    es.addEventListener("reset", () => void recover("reset"));
    es.onerror = () => {
      flush();
      closeStream();
      reconnectLater("The stream dropped; resuming from the last cursor.");
    };
  };

  /** History is missing (expired) or the index was rebuilt (reset): reload, keep everything the person set. */
  const recover = async (reason: "expired" | "reset", floor: string | null = null): Promise<void> => {
    if (recovering || stopped) return;
    recovering = true;
    flush();
    closeStream();
    const before = status.cursor;
    publish({ state: "connecting", reason: reason === "expired" ? "History was missed; reloading." : "The observer rebuilt its index; reloading.", gaps: status.gaps + (reason === "expired" ? 1 : 0), resets: status.resets + (reason === "reset" ? 1 : 0) });
    try {
      const session = await client.session();
      publish({ generation: session.generation });
      if (reason === "expired") {
        markers += 1;
        apply([clientEvent("client.history_missing", markers, confirmed(), { reason, after: before, resumed_at: floor } as AnyV3Event["data"])]);
      }
      // The bounded start again: a short history from the epoch's start (what is held de-duplicates),
      // a long one (or one whose start has expired) from the summaries and its newest window. Never
      // the observer's whole state.
      let after = await startWindow(session.generation);
      after = await backfillFrom(after);
      publish({ cursor: after });
      recovering = false;
      openLive();
    } catch (error) {
      recovering = false;
      reconnectLater(error instanceof Error ? error.message : "Recovery failed.");
    }
  };

  /** Backfill, starting at the floor when the requested cursor has expired. */
  const backfillFrom = async (after: string): Promise<string> => {
    try {
      return await backfill(after);
    } catch (error) {
      if (error instanceof ObserverError && error.kind === "cursor_expired" && typeof error.detail.floor === "string") return backfill(error.detail.floor);
      throw error;
    }
  };

  const connect = async (): Promise<void> => {
    if (stopped) return;
    try {
      const session = await client.session();
      if (session.nowMs !== null) store.observeClock(session.nowMs);
      // The observer answered: by its clock when it says it, else by this browser's.
      const answeredAt = session.nowMs ?? options.wallClock?.() ?? null;
      if (answeredAt !== null) publish({ heardAt: answeredAt });
      const held = parseCursor(status.cursor);
      if (held && held.generation !== session.generation) {
        publish({ generation: held.generation });
        await recover("reset");
        return;
      }
      publish({ generation: session.generation, state: status.state === "reconnecting" || status.state === "disconnected" ? status.state : "connecting" });
      const start = status.cursor ?? (await startWindow(session.generation));
      const cursor = await backfill(start);
      publish({ cursor });
      learnLoadedApprovers();
      // Whether anything may be at work, at once from the status already read: never a moment of "at work" on a quiet history.
      checkStill();
      openLive();
    } catch (error) {
      if (error instanceof ObserverError && error.kind === "cursor_expired") return recover("expired");
      if (error instanceof ObserverError && error.kind === "cursor_reset") return recover("reset");
      if (error instanceof ObserverError && error.kind === "unauthorized") {
        // 401: the observer does not know this browser. Retrying cannot help; a new link can.
        publish({ state: "no-session", reason: error.message, staleSince: confirmed() || null });
        return;
      }
      if (error instanceof ObserverError && error.kind === "invalid") {
        publish({ state: "disconnected", attempts: 0, reason: error.message, staleSince: confirmed() || null });
        return;
      }
      reconnectLater(error instanceof Error ? error.message : "The observer could not be reached.");
    }
  };

  /**
   * The newest `want` records by time (`/series` says how many fall in each time bucket; `/history`
   * reads from the bucket where they begin, in time order), or null when the observer has neither
   * route or either refuses: the window is then read by position, as before.
   */
  const newestByTime = async (want: number): Promise<EngineEvent[] | null> => {
    if (!client.series || !client.history) return null;
    try {
      const s = await client.series();
      let sum = 0;
      let fromMs: number | null = null;
      for (let i = s.buckets.length - 1; i >= 0; i--) {
        const b = s.buckets[i] as { fromMs: number; count: number };
        sum += b.count;
        fromMs = b.fromMs;
        if (sum >= want) break;
      }
      if (fromMs === null) return null;
      const out: EngineEvent[] = [];
      let next: string | null = null;
      for (let pages = 0; pages < 1000; pages++) {
        const page = await client.history(fromMs, next);
        seeTotal(page.head);
        out.push(...parseAll(page.events));
        publish({ loading: { read: out.length, of: Math.max(out.length, sum) } });
        if (!page.more || !page.next || page.next === next) break;
        next = page.next;
      }
      return out;
    } catch (error) {
      if (error instanceof ObserverError) return null;
      throw error;
    }
  };

  /**
   * Where a fresh page starts (D17): from the beginning when the history is short and whole;
   * otherwise from the observer's summaries and its newest `liveWindow` events (see the header).
   * Returns the cursor to read on from.
   */
  const startWindow = async (generation: string): Promise<string> => {
    const origin = `${generation}.0`;
    let head: number | null = null;
    let floor = 0;
    try {
      const probe = await client.events(origin, 1);
      head = parseCursor(probe.head)?.pos ?? null;
      floor = parseCursor(probe.floor)?.pos ?? 0;
    } catch (error) {
      if (!(error instanceof ObserverError) || error.kind !== "cursor_expired") throw error;
      head = parseCursor(typeof error.detail.head === "string" ? error.detail.head : null)?.pos ?? null;
      floor = parseCursor(typeof error.detail.floor === "string" ? error.detail.floor : null)?.pos ?? 0;
    }
    seeTotal(head);
    if (head === null || (head <= liveWindow && floor === 0)) return origin;
    // The summaries first: the window's events read next reach at least as far as they describe, so
    // whatever changed after them is an event of the window, and is left to the events.
    let summaries: Awaited<ReturnType<ObserverClient["summaries"]>> | null = null;
    try {
      summaries = await client.summaries();
    } catch (error) {
      if (!(error instanceof ObserverError)) throw error;
    }
    const from = Math.max(floor, head - liveWindow);
    let cursor = `${generation}.${from}`;
    const events: EngineEvent[] = [];
    let read = 0;
    // The newest `liveWindow` records by time, not by arrival: an observer that has just started reads
    // each source whole in turn, so its newest positions are whichever source it read last, and the
    // page's newest records would depend on that order (one load "Reconstructed", the next "Partial").
    // Read by time (`/series` then `/history`); the live stream then goes on from the head read above.
    const byTime = await newestByTime(head - from);
    if (byTime) {
      events.push(...byTime);
      cursor = `${generation}.${head}`;
    } else {
      for (;;) {
        const page = await client.events(cursor, pageLimit);
        seeTotal(page.head);
        events.push(...parseAll(page.events));
        read += page.events.length;
        // How far the history has loaded: said in words while the window is read (it is applied at once, at the end).
        publish({ loading: { read, of: Math.max(read, head - from) } });
        cursor = page.next ?? cursor;
        if (!page.more) break;
      }
    }
    if (!events.length) return cursor;
    let t0 = Infinity;
    for (const e of events) if (isV3(e) && e.time.order_ms < t0) t0 = e.time.order_ms;
    markers += 1;
    const seeds: EngineEvent[] = [clientEvent("client.history_missing", markers, t0 - 1, { reason: "window", after: null, resumed_at: null } as AnyV3Event["data"])];
    const seed = summaries ? untouched(summaries.state, events) : null;
    if (seed) {
      markers += 1;
      seeds.push(clientEvent("client.snapshot_applied", markers, t0 - 1, { cursor: summaries?.cursor ?? "", generation, state: seed } as AnyV3Event["data"]));
    }
    apply([...seeds, ...events]);
    publish({ cursor, loading: null });
    return cursor;
  };

  // Nothing recorded for a while, with what the status says of who may be at work (sim/now.ts
  // recordSilence): every reading of a ticket says only that. Asked with each status read and each
  // second (a record arriving, or the history loading, changes the answer).
  let lastStatus: FactoryStatus | null = null;
  const checkStill = (): void => {
    const f = lastStatus;
    const silence = f
      ? recordSilenceFrom({ running: f.running?.running, recordedState: f.recordedState, leasePresent: f.supervisor.leasePresent, heartbeatFresh: f.supervisor.heartbeatFresh, claims: f.claims ?? null, lastRecordAt: log.headTime(), wallNow: options.wallClock?.() ?? Number.NEGATIVE_INFINITY })
      : null;
    if (setRecordSilence(silence)) store.logChanged();
  };

  const checkStale = (): void => {
    checkStill();
    if (status.state !== "live") return;
    if (clock.now() - lastMessageWall > staleAfterMs) publish({ state: "stale", staleSince: confirmed() || null, reason: "Nothing heard from the observer; what is shown may have changed." });
  };

  const readStatus = async (): Promise<void> => {
    try {
      const s = await client.factoryStatus();
      let merged = s;
      try {
        // `/health` adds the delivery hold and the per-stream runtime (observer M6.2); optional.
        const h = await client.health();
        // and the streams' runtimes summed and the observer's history completeness (observer M6.2).
        merged = { ...s, delivery: h.delivery ?? s.delivery, sources: s.sources.some((x) => x.runtime) || !h.sources.length ? s.sources : h.sources, runtime: h.runtime, history: h.history };
        seeTotal(h.head);
      } catch {
        // An older observer: no delivery figure.
      }
      store.setFactoryStatus(merged);
      lastStatus = merged;
      checkStill();
      publish({ deliveryLagMs: merged.delivery?.lastHoldMs ?? status.deliveryLagMs, supervisor: { heartbeatAgeSeconds: s.supervisor.heartbeatAgeSeconds, live: s.supervisor.heartbeatFresh, present: s.supervisor.leasePresent === true, readAt: s.readAt } });
    } catch {
      // Status is advisory; the stream's own state already says whether the observer answers.
    }
  };

  return {
    async start() {
      stopped = false;
      publish({ state: "connecting" });
      staleTimer = timers.setInterval(checkStale, 1000);
      statusTimer = timers.setInterval(() => void readStatus(), options.statusEveryMs ?? 10_000);
      void readStatus();
      await connect();
    },
    stop() {
      stopped = true;
      flush();
      closeStream();
      if (retryTimer !== null) timers.clearTimeout(retryTimer);
      if (staleTimer !== null) timers.clearInterval(staleTimer);
      if (statusTimer !== null) timers.clearInterval(statusTimer);
      retryTimer = staleTimer = statusTimer = null;
      setRecordSilence(null);
      publish({ state: "disconnected", attempts: 0, reason: "Closed.", staleSince: confirmed() || null });
    },
    status: () => ({ ...status, received: status.received }),
    flush,
  };
}

/**
 * The part of the observer's summaries no event of `events` touches (by ids and entity refs): their
 * state at the summaries' cursor is their state through the whole window, so it may stand at the
 * window's start. Everything an event of the window touches is left to the events. Null when nothing
 * is left.
 */
/** The event types that open a ticket's cell in the scene (sim/reduce-v3.ts ensureCell). */
const OPENS_CELL: ReadonlySet<string> = new Set([
  "dependency.resolved",
  "dependency.blocked",
  "work.scheduled",
  "work.claimed",
  "station.observed",
  "station.entered",
  "station.exited",
  "gate.evaluated",
  "build.task_completed",
  "verify.targets_listed",
  "verify.check_recorded",
  "review.round_started",
  "review.verdict_submitted",
  "review.decided",
  "review.finding",
  "human.approval_recorded",
  "merge.completed",
  "cleanup.completed",
  "run.recorded",
  "artifact.recorded",
  "history.began",
]);

export function untouched(state: ObserverSnapshotState, events: readonly EngineEvent[]): ObserverSnapshotState | null {
  const touched = new Set<string>();
  // The tickets the window opens a cell for (OPENS_CELL): a ticket the window names only in records that
  // open nothing (a supervisor's human.required, its execution's stream) would otherwise be neither
  // seeded nor opened, and never shown ("none of its records have reached this page yet").
  const opened = new Set<string>();
  // The slices the window materializes: a slice it names only otherwise (its ticket's records, another
  // slice's dependency on it) is seeded too, when the scene does not hold it, so it is never shown as
  // "nothing recorded" and a dependency on it is never read as blocking after it was integrated.
  const materialized = new Set<string>();
  // The tickets whose station entries reach into the window: any other ticket the window opens is at
  // the station its summary names (`current_visit`) since before the window, in the stage the summary says.
  const entered = new Set<string>();
  // The executions whose claim or start is in the window: any other one the window names is in the state
  // the summary gives (a run still running is never shown as merely claimed).
  const began = new Set<string>();
  for (const e of events) {
    if (!isV3(e)) continue;
    const ids = e.ids;
    if (ids.slice_id) touched.add(`slice:${ids.slice_id}`);
    if (ids.ticket_id) touched.add(`cell:${ids.ticket_id}`);
    if (ids.execution_id) touched.add(`execution:${ids.execution_id}`);
    for (const r of e.entities) touched.add(r);
    if (ids.ticket_id && OPENS_CELL.has(e.type)) opened.add(ids.ticket_id);
    if (ids.ticket_id && (e.type === "station.entered" || e.type === "station.observed")) entered.add(ids.ticket_id);
    if (ids.execution_id && (e.type === "work.claimed" || e.type === "execution.started")) began.add(ids.execution_id);
    if (ids.slice_id && e.type === "slice.materialized") materialized.add(ids.slice_id);
  }
  const slices = (state.slices ?? []).flatMap((x) => {
    if (!touched.has(`slice:${x.slice_id}`) && !(x.ticket_id && touched.has(`cell:${x.ticket_id}`))) return [x];
    return materialized.has(x.slice_id) ? [] : [{ ...x, if_absent: true }];
  });
  const cells = (state.cells ?? []).flatMap((c) => {
    if (!touched.has(`cell:${c.ticket_id}`) && !(c.slice_id && touched.has(`slice:${c.slice_id}`))) return [{ ...c, current: true }];
    // Named by the window but never opened by it: seeded only when the scene does not hold it already.
    if (!opened.has(c.ticket_id)) return [{ ...c, if_absent: true, current: true }];
    // Opened by the window, but none of its station entries is in it: its stage and the station at work
    // now come from the summary, so it is never shown as held or as not yet visited while it is at work.
    return entered.has(c.ticket_id) ? [] : [{ ...c, current: true }];
  });
  const executions = (state.executions ?? []).filter((x) => !began.has(x.execution_id) || (!touched.has(`execution:${x.execution_id}`) && !(x.ticket_id && touched.has(`cell:${x.ticket_id}`))));
  if (!slices.length && !cells.length && !executions.length) return null;
  return { slices, cells, executions, gates: [], history: state.history ?? null };
}

function safeJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

/** The definitions a live scene has: none (titles come from records; what is missing is marked unknown). */
export const LIVE_DEFINITIONS: ProductDefinitions = { project: { id: "", name: "", integrationBranch: "" }, epics: {}, slices: {} };

/** A live log: checkpoints every 128 events, 256 scenes cached, the newest 50,000 events retained (about 60 MB of heap, measured). */
export function createLiveLog(options: { readonly retain?: number; readonly checkpointEvery?: number; readonly origin?: string | null; readonly lineage?: object } = {}): SceneLog {
  return createSceneLog({ definitions: LIVE_DEFINITIONS, provenance: provenance("live", options.origin ?? null), checkpointEvery: options.checkpointEvery ?? 128, cacheSize: 256, retain: options.retain ?? 50_000, lineage: options.lineage });
}

/** A store and a source wired together: the Live Factory. The caller starts the source. */
export function createLiveFactory(options: Omit<LiveSourceOptions, "log" | "store"> & { readonly retain?: number; readonly wallClock?: () => number }): { readonly store: SceneStore; readonly source: LiveSource; readonly log: SceneLog } {
  const log = createLiveLog({ retain: options.retain });
  const store = createSceneStore({ source: "live", log, clock: options.clock, wallClock: options.wallClock });
  const source = createLiveSource({ ...options, log, store });
  return { store, source, log };
}
