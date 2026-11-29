/**
 * Stopping the Factory Floor from the Floor (0.29.0): the observer serving this page stops, and the
 * Factory's own work goes on. Not "Stop the Factory" (src/needs, which stops the work). Offered only
 * where the observer's session says it can (`capabilities.host_stop`). Plain functions, so the words
 * and the call are tested (test/floor-stop.test.mjs) without React.
 */
import type { ObserverClient } from "../live";

/** The control, its confirmation and its refusal, in a person's words. */
export const STOP_FLOOR_WORDS = {
  control: "Stop the Factory Floor",
  title: "Stop the Factory Floor?",
  description: "This closes the Factory Floor. It does not stop a Factory.",
  verb: "Stop the Factory Floor",
  cancel: "Keep it open",
  refused: "The Factory Floor was not stopped",
} as const;

/**
 * The confirmation's sentence, true to what the page knows (the Factory's status, as "Needs you" reads
 * it): a Factory running here keeps working; with none running, it says so; not known, only what stopping does.
 */
export function stopFloorDescription(running: boolean | null | undefined, worked = 0): string {
  if (running === true) return "This closes the Factory Floor. The Factory running here keeps working.";
  // A ticket under way in a Claude Code session with no supervisor: it is said, so "no Factory" never reads as nothing at work.
  if (running === false && worked > 0) return `This closes the Factory Floor. No Factory supervisor is running here; ${worked === 1 ? "the ticket being worked in a Claude Code session keeps" : `the ${worked} tickets being worked in Claude Code sessions keep`} working.`;
  if (running === false) return "This closes the Factory Floor. No Factory is running here.";
  return STOP_FLOOR_WORDS.description;
}

/** Ask the observer to stop: `POST /api/v1/host/stop`. A refusal comes back in the observer's own words. */
export async function stopFloor(client: Pick<ObserverClient, "stopHost"> | null | undefined): Promise<{ readonly ok: true } | { readonly ok: false; readonly message: string }> {
  if (!client?.stopHost) return { ok: false, message: "This observer cannot be stopped from the page." };
  try {
    await client.stopHost();
    return { ok: true };
  } catch (error) {
    return { ok: false, message: error instanceof Error && error.message ? error.message : "The observer did not answer." };
  }
}
