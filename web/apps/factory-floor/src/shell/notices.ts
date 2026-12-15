/**
 * The words for the observer connection and the honest empty and failure notices, as pure functions
 * (SourceBadge.tsx draws them). Round 6, defect 12: the Factory's steady state on this machine (not
 * enabled, paused) is a chip in the top bar, chosen apart from the notice over the stage, so it never
 * covers the Atlas and never hides an empty or failing stage's notice.
 */
import { isStale, type ConnectionStatus } from "../scene/connection";
import type { Unpushed } from "../scene/connection";
import type { SceneSource } from "../sim";
import { isMoment, wallMoment } from "./time";

export interface ConnectionLook {
  state: "connecting" | "live" | "reconnecting" | "stale" | "disconnected";
  label: string;
  /** For screen readers and the announcer. */
  sentence: string;
  /** Live, but a source the observer follows is gone or unreadable (M6.6): its kind in words. */
  unavailable?: string;
}

/** A source's kind in words (M6.6): never its path. */
function sourceKindWords(key: string): string {
  if (key === "ledger") return "MACH's list of incoming work";
  if (key === "runs") return "the run records";
  if (key.startsWith("cell/")) return "a cell's lifecycle log";
  if (key.startsWith("stream/")) return "an execution stream";
  if (key.startsWith("exec/")) return "an execution record";
  if (key.startsWith("archive/")) return "the archive";
  return "a Factory file";
}

/** States in which the observer cannot read a source now. */
const UNAVAILABLE_STATES = new Set(["gone", "unreadable", "missing", "error"]);
/** Sources that are never legitimately finished: their "ended" means the file went away. */
const NEVER_ENDS = new Set(["ledger", "runs"]);

/**
 * M6.6 (reliability defect 4): the sources the observer follows that are gone or unreadable, as
 * words by kind ("the intake log", "a cell's lifecycle log"), or null when every source is readable.
 * Read from the status the live source already polls (`/factory/status` and `/health`
 * `freshness.sources`), so it clears on the next poll after the source returns.
 */
export function unavailableSourceWords(sources: readonly { readonly key: string; readonly state: string | null }[] | null | undefined): string | null {
  if (!sources?.length) return null;
  const kinds: string[] = [];
  for (const s of sources) {
    const out = (s.state !== null && UNAVAILABLE_STATES.has(s.state)) || (s.state === "ended" && NEVER_ENDS.has(s.key));
    if (!out) continue;
    const words = sourceKindWords(s.key);
    if (!kinds.includes(words)) kinds.push(words);
  }
  return kinds.length ? kinds.join(", ") : null;
}

/** The words for a connection. Times are factory time (the stream's), never the browser's clock. `unavailable`: unavailableSourceWords. */
export function connectionLook(c: ConnectionStatus, unavailable: string | null = null): ConnectionLook {
  const since = isMoment(c.staleSince) ? wallMoment(c.staleSince).inline : null;
  switch (c.state) {
    case "connecting": {
      // Loading a long history takes a while: how far it has got, in words, never a bare "Connecting".
      const l = c.loading;
      if (l && l.read > 0) {
        const of = l.of !== null && l.of >= l.read ? ` of ${l.of.toLocaleString("en-GB")}` : "";
        return { state: "connecting", label: `Loading the history: ${l.read.toLocaleString("en-GB")}${of} records`, sentence: `Loading the history: ${l.read.toLocaleString("en-GB")}${of} records read. The page shows it once the newest records are in.` };
      }
      return { state: "connecting", label: "Connecting", sentence: "Connecting to the observer." };
    }
    case "live":
      if (unavailable)
        return {
          state: "live",
          label: `Live · a source is unavailable: ${unavailable}`,
          sentence: `Connected, but a source is unavailable: ${unavailable}. What it records is not arriving; the history shown may be incomplete until it returns.`,
          unavailable,
        };
      return { state: "live", label: "Live", sentence: "Connected: receiving live." };
    case "stale":
      return { state: "stale", label: since ? `Stale since ${since}` : "Stale", sentence: `Nothing heard from the observer${since ? ` since ${since}` : ""}. What is shown is as last seen.` };
    case "reconnecting":
      return { state: "reconnecting", label: "Reconnecting", sentence: "The connection dropped. Reconnecting, from the last record received." };
    case "disconnected":
      // The source says disconnected after several failed attempts and keeps retrying (attempts > 0).
      if (c.attempts > 0) return { state: "disconnected", label: "Disconnected, retrying", sentence: `The observer cannot be reached${since ? ` since ${since}` : ""}. Retrying; what is shown is as last seen.` };
      return { state: "disconnected", label: "Disconnected", sentence: `Disconnected${c.reason ? `: ${c.reason}` : "."}` };
    case "no-session":
      return { state: "disconnected", label: "No session", sentence: "The observer does not know this browser: the session expired or was dropped. Open the observer's new link." };
  }
}

export interface Notice {
  key: string;
  tone: "info" | "warning" | "danger";
  title: string;
  body: string;
  /** A steady state of the Factory that leaves what is shown complete: said in the top bar, not over the stage. */
  chip?: string;
}

/** Pure: which notice goes over the stage, and which in the chip. */
export function noticesFor({ source, connection, empty, settled, notice, observer, factory }: {
  source: SceneSource;
  connection: ConnectionStatus | null;
  empty: boolean;
  settled: boolean;
  notice: string | null | undefined;
  observer: string | null | undefined;
  factory: { factoryPresent?: boolean | null; enabled?: boolean | null; paused?: boolean | null } | null | undefined;
}): { stage: Notice | null; chip: Notice | null } {
  if (source === "simulation") {
    if (notice) return { stage: { key: "sim", tone: "info", title: notice, body: observer === "no-session" ? "An observer answered but this browser has no session with it. /mach floor in Claude Code prints a link; each link works once." : "Nothing here is real execution. Real history appears when the page is opened from the observer's link." }, chip: null };
    return { stage: null, chip: null };
  }
  const chip: Notice | null =
    factory?.factoryPresent !== false && factory?.enabled === false && source === "live"
      ? { key: "disabled", chip: "Unattended runs: off", tone: "info", title: "Unattended runs: off on this machine", body: "MACH is installed, and the Factory Floor shows what is recorded. Only the Factory Supervisor, which runs work unattended, is off on this machine. /mach pull in Claude Code hands it the ready work; the Factory Floor never starts work itself." }
      : factory?.factoryPresent !== false && factory?.paused && source === "live"
        ? { key: "paused", chip: "Factory paused", tone: "info", title: "The Factory is paused on this machine", body: "Recorded work stays as it is until an engineer resumes it, outside the Factory Floor." }
        : null;
  const stage = ((): Notice | null => {
    if (connection && connection.state === "no-session") {
      return { key: "session", tone: "danger", title: "No observer session", body: "The observer no longer knows this browser: the session expired, or the observer was restarted. /mach floor in Claude Code prints a new link; open it." };
    }
    if (connection && isStale(connection)) {
      const look = connectionLook(connection);
      return { key: `stale-${look.state}`, tone: look.state === "disconnected" ? "danger" : "warning", title: look.state === "disconnected" ? "Observer unreachable: as last seen" : "As last seen", body: `${look.sentence} Work shown as executing may have changed; nothing moves until the observer answers again${look.state === "disconnected" ? ", and it will reconnect by itself when it does" : ""}.` };
    }
    if (factory?.factoryPresent === false) {
      return { key: "no-factory", tone: "info", title: "No Factory state in this project", body: "The observer is running, but this project has no .factory folder yet, so there is nothing to show. It appears here when MACH is installed and work starts." };
    }
    if (empty && settled && (!connection || connection.state === "live")) {
      return { key: "empty", tone: "info", title: "No Factory activity recorded yet", body: "Connected and waiting: events appear here as the Factory records them." };
    }
    return null;
  })();
  return { stage, chip };
}


/**
 * Tickets merged on main on this computer and not on GitHub (merge.method "local" never pushes): one quiet
 * chip in the top bar, information and not an alarm, with what to do. The words are the page's own, built from
 * the ticket IDs and numbers the observer passes on; null when there are none or the page is not live.
 */
export function unpushedNotice(source: SceneSource, unpushed: Unpushed | null | undefined): Notice | null {
  if (source !== "live" || !unpushed || unpushed.count < 1 || !unpushed.tickets.length) return null;
  const n = unpushed.count;
  const where = unpushed.github ? "GitHub" : "origin";
  const branch = unpushed.branch ?? "main";
  const shown = unpushed.tickets.slice(0, 10);
  const more = n - shown.length;
  const names = more > 0 ? `${shown.join(", ")} and ${more} more` : shown.length > 1 ? `${shown.slice(0, -1).join(", ")} and ${shown[shown.length - 1]}` : shown[0]!;
  const tickets = n === 1 ? "1 merged ticket" : `${n} merged tickets`;
  return {
    key: "unpushed",
    tone: "info",
    chip: `${n === 1 ? "1 ticket" : `${n} tickets`} not on ${where}`,
    title: `${tickets} ${n === 1 ? "is" : "are"} on ${branch} on this computer and not on ${where}`,
    body: `${n === 1 ? "Ticket" : "Tickets"} ${names} ${n === 1 ? "was" : "were"} merged here, and MACH never pushes ${branch}. Push ${branch}, or open a pull request for it, so others get them; with merge.method "pr" in .factory/config.json each ticket gets its own pull request and is reviewed on its own.`,
  };
}

/** What makes two looks the same announcement: the state, and (M6.6) which sources are unavailable. */
export function lookKey(look: ConnectionLook): string {
  return look.unavailable ? `${look.state}|${look.unavailable}` : look.state;
}
