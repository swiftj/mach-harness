/**
 * DEVELOPMENT ONLY. The fixture answers for a plan shared with the team before anything is ready (0.53.0), used by
 * fixtureTransport under `vite --mode fixtures`. Every answer is a real `mach studio` run (web/fixtures/scenarios/share.mjs).
 *
 *   ?fixture=status.shared-plan      EPIC-001 shared: SLICE-001 ready to build, SLICE-002 a shared draft changed since
 *                                    shared, SLICE-003 assigned to ben-pm, SLICE-004 assigned to ada-pm (the person),
 *                                    SLICE-005 a draft its author took off GitHub; EPIC-002 and SLICE-006 only on this
 *                                    computer. Refresh answers with MACH's sentence for the draft taken off GitHub.
 *   ?fixture=status.shared-nothing   nothing shared yet: the line "Share with your team" leads
 *   &share=stopped                   the first share stops part way (MACH's sentence, "Share again"); the next one works
 *   &placeholder=none                no reserved number without a slice
 *
 * Mine (status with mine) answers with status.shared-plan-mine. share.preview answers for the scope asked: the whole plan,
 * an epic, a slice only on this computer, or a shared draft changed since (SLICE-002). slice.assign answers for "me", for
 * a login the stand-in GitHub knows (ben-pm, erin-eng) and, for any other login, with GitHub not taking it; a login MACH
 * does not accept gets its refusal. The adjustments: the IDs and the login in an answer are set to the ones asked about.
 */
import type { EngineRun, TransportResponse } from "@mach/ui/api";
import { devParam, devState } from "./devState";

const files = import.meta.glob<EngineRun<unknown>>("../../../../fixtures/*.json", { import: "default" });

async function load(name: string): Promise<EngineRun<unknown>> {
  const loader = files[`../../../../fixtures/${name}.json`];
  if (!loader) throw new Error(`fixture ${name} is missing`);
  return JSON.parse(JSON.stringify(await loader())) as EngineRun<unknown>;
}

const ok = (value: unknown): TransportResponse => ({ status: 200, json: { ok: true, data: value } });
const answer = (run: EngineRun<unknown>): TransportResponse =>
  run.data !== null
    ? ok(run.data)
    : { status: 422, json: { ok: false, error: run.hint ? { kind: "refused", message: run.refused ?? "Refused.", hint: run.hint } : { kind: "refused", message: run.refused ?? "Refused." } } };

/** Every login the scenario's stand-in GitHub knows. */
const KNOWN = new Set(["ada-pm", "ben-pm", "erin-eng"]);

/** Swaps one text for another everywhere in an answer: an ID or a login, as asked. */
function swap<T>(value: T, from: string, to: string): T {
  if (from === to) return value;
  return JSON.parse(JSON.stringify(value).split(from).join(to)) as T;
}

/** Answers one sharing operation, or null when the request is not one this module answers. */
export async function shareRoute(path: string, args: Record<string, unknown>): Promise<TransportResponse | null> {
  const op = path.startsWith("/api/ops/") ? path.slice("/api/ops/".length) : null;
  const sliceId = typeof args.slice_id === "string" ? args.slice_id : null;
  const epicId = typeof args.epic_id === "string" ? args.epic_id : null;
  switch (op) {
    case "status":
      if (args.mine !== true) return null;
      return answer(await load("status.shared-plan-mine"));
    case "refresh":
      if (devParam("fixture") !== "status.shared-plan" || devParam("refresh")) return null;
      return answer(await load("refresh.shared-withdrawn"));
    case "share.preview": {
      if (sliceId === "SLICE-002") return answer(await load("share.preview-again"));
      if (sliceId) return answer(swap(await load("share.preview-slice"), "SLICE-006", sliceId));
      if (epicId) return answer(swap(await load("share.preview"), "EPIC-001", epicId));
      return answer(await load("share.everything-preview"));
    }
    case "share": {
      if (devParam("share") === "stopped" && devState.shareAsked++ === 0) return answer(await load("share.stopped"));
      if (sliceId) return answer(swap(await load("share.again"), "SLICE-002", sliceId));
      if (epicId) return answer(swap(await load("share.epic"), "EPIC-001", epicId));
      return answer(await load("share.everything"));
    }
    case "unshare":
      return answer(swap(await load("unshare"), "SLICE-004", sliceId ?? "SLICE-004"));
    case "slice.assign": {
      const to = typeof args.to === "string" ? args.to : "";
      if (to === "me") return answer(swap(await load("slice.assign.me"), "SLICE-004", sliceId ?? "SLICE-004"));
      if (!/^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$/.test(to)) return answer(swap(await load("slice.assign.refused"), "not a login", to));
      if (KNOWN.has(to)) return answer(swap(swap(await load("slice.assign.someone"), "SLICE-003", sliceId ?? "SLICE-003"), "ben-pm", to));
      return answer(swap(swap(await load("slice.assign.not-taken"), "SLICE-004", sliceId ?? "SLICE-004"), "nobody-here", to));
    }
    case "slice.unassign":
      return answer(swap(await load("slice.unassign"), "SLICE-003", sliceId ?? "SLICE-003"));
    case "slice.placeholder":
      if (devParam("placeholder") === "none") return answer(await load("slice.placeholder.none"));
      return answer(await load(args.confirm === true ? "slice.placeholder" : "slice.placeholder.preview"));
  }
  return null;
}
