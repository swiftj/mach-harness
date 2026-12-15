/**
 * DEVELOPMENT ONLY. The fixture answers for an epic's scope (0.52.0), used by fixtureTransport under `vite --mode fixtures`:
 * the epic form's `for` and `demo`, MACH's scope notes, moving a slice to another epic and splitting an epic.
 *
 *   ?fixture=status.epic-scope       an epic with who sees a difference and what to show (EPIC-001), one with a scope
 *                                    note (EPIC-002), a slice with a scope note (SLICE-002) and a slice with a move
 *                                    warning (SLICE-001)
 *
 * epic.add answers with a scope note, epic.set with none; slice.move with `to_epic` answers the move of SLICE-001 to
 * EPIC-002 with a warning; epic.split answers the split of SLICE-002 and SLICE-003 into EPIC-003. The answers' IDs are set to the ones the screen asked about.
 */
import type { EngineRun, EpicSplit, LooseJson, OperationResult, SliceMoveToEpic, Status, TransportResponse } from "@mach/ui/api";
import epicAddScope from "../../../../fixtures/epic.add.scope.json";
import epicSetScope from "../../../../fixtures/epic.set.scope.json";
import epicSplitRun from "../../../../fixtures/epic.split.json";
import sliceMoveToEpic from "../../../../fixtures/slice.move.to-epic.json";
import statusEpicScope from "../../../../fixtures/status.epic-scope.json";

/** Checks the file's shape against the engine type at compile time, then narrows to it. */
function run<T>(json: LooseJson<EngineRun<T>>): EngineRun<T> {
  return json as EngineRun<T>;
}

/** Every scope fixture by its file name. */
export const scopeRuns = {
  "epic.add.scope": run<OperationResult<"epic.add">>(epicAddScope),
  "epic.set.scope": run<OperationResult<"epic.set">>(epicSetScope),
  "epic.split": run<EpicSplit>(epicSplitRun),
  "slice.move.to-epic": run<SliceMoveToEpic>(sliceMoveToEpic),
  "status.epic-scope": run<Status>(statusEpicScope),
};

const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value)) as T;
const ok = (value: unknown): TransportResponse => ({ status: 200, json: { ok: true, data: value } });
const data = <T,>(found: EngineRun<unknown>): T => clone(found.data as T);

/** Answers one scope operation, or null when the request is not one this module answers. */
export function scopeRoute(path: string, args: Record<string, unknown>): TransportResponse | null {
  const op = path.startsWith("/api/ops/") ? path.slice("/api/ops/".length) : null;
  switch (op) {
    case "epic.add": {
      const result = data<{ epic: Record<string, unknown> }>(scopeRuns["epic.add.scope"]);
      Object.assign(result.epic, { title: args.title, acceptance_criteria: args.criterion }, args.for ? { for: args.for } : {}, args.demo ? { demo: args.demo } : {});
      return ok(result);
    }
    case "epic.set": {
      const result = data<{ epic: Record<string, unknown> }>(scopeRuns["epic.set.scope"]);
      result.epic.epic_id = args.epic_id;
      if (typeof args.title === "string") result.epic.title = args.title;
      for (const key of ["for", "demo"] as const) if (typeof args[key] === "string") result.epic[key] = args[key] || undefined;
      return ok(result);
    }
    case "slice.move": {
      if (typeof args.to_epic !== "string") return null;
      const result = data<{ moved: string; epic_id: string }>(scopeRuns["slice.move.to-epic"]);
      result.moved = String(args.slice_id);
      result.epic_id = args.to_epic;
      return ok(result);
    }
    case "epic.split": {
      const result = data<{ moved: string[]; from_epic: { epic_id: string }; epic: { title: string } }>(scopeRuns["epic.split"]);
      result.from_epic.epic_id = String(args.epic_id);
      result.epic.title = String(args.title);
      result.moved = args.slice as string[];
      return ok(result);
    }
  }
  return null;
}
