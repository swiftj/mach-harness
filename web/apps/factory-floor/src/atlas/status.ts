/**
 * The drawing's one line on whether anything is happening (the title block, live only): what is at
 * work, and how long ago the newest record was. Pure: words from what the page already holds, so a
 * quiet line reads as quiet on purpose. It never says more than the records and `factory status` do.
 */
import { agoWords } from "../shell/freshness";

export interface PlantStatus {
  /** Whether the line is drawn lit: a ticket is at work, or a Factory runs here. */
  readonly lit: boolean;
  readonly text: string;
}

export function plantStatus(input: {
  /** Tickets with an execution at work now (none on a held frame). */
  readonly working: number;
  /** Tickets waiting for a person or stopped. */
  readonly needPerson: number;
  /** MACH's `factory status`: a Factory runs here, does not, or the page cannot tell (null). */
  readonly running: boolean | null;
  /** The connection is not live, or the records are quiet: nothing is said to be at work. */
  readonly held: boolean;
  /** Time of the newest record received, or null when there is none. */
  readonly lastRecordAt: number | null;
  readonly wallNow: number;
}): PlantStatus {
  const { working, needPerson, running, held, lastRecordAt, wallNow } = input;
  if (lastRecordAt === null) return { lit: running === true && !held, text: running === true && !held ? "A Factory is running. Nothing is recorded yet." : "Nothing is recorded yet." };
  const waits = needPerson > 0 ? `${needPerson} ticket${needPerson === 1 ? " waits" : "s wait"} for a person. ` : "";
  const last = `${waits}Last record ${agoWords(wallNow - lastRecordAt)}.`;
  if (held) return { lit: false, text: running === false ? `Nothing is running. ${last}` : last };
  if (working > 0) return { lit: true, text: `${working} ticket${working === 1 ? "" : "s"} at work. ${last}` };
  if (running === true) return { lit: true, text: `A Factory is running, no ticket at work. ${last}` };
  if (running === false) return { lit: false, text: `Nothing is running. ${last}` };
  return { lit: false, text: `No ticket at work. ${last}` };
}
