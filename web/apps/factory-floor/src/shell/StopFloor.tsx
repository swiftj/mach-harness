/**
 * "Stop the Factory Floor": a quiet text control at the foot of the source menu, far from "Stop the
 * Factory" in the top bar (which stops the work). It asks first, then the page shows that the Floor
 * is stopped. Drawn only where the observer says it can be stopped from here. The confirmation lives
 * outside the menu, so closing the menu never takes the question away.
 */
import { useState } from "react";
import { ConfirmDialog } from "@mach/ui";
import { useSource } from "./source/context";
import { STOP_FLOOR_WORDS, stopFloor, stopFloorDescription } from "./floorStop";
import { ticketsUnderWay } from "./freshness";
import { useSceneStore } from "../scene";

/** The control in the source menu; nothing where the observer cannot be stopped from here. */
export function StopFloorButton({ onClick }: { onClick: () => void }) {
  const { can } = useSource();
  if (!can?.stopFloor) return null;
  return (
    <div className="mt-1 border-t border-line px-2 pb-1 pt-2">
      <button type="button" onClick={onClick} className="text-caption text-ink-muted underline decoration-1 underline-offset-[3px] hover:text-ink" data-floor-stop="">
        {STOP_FLOOR_WORDS.control}
      </button>
    </div>
  );
}

/** The question before the Floor stops, and the observer's refusal if it says no. */
export function StopFloorDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { can, client, floorStopped } = useSource();
  const [error, setError] = useState<string | null>(null);
  // Whether a Factory runs here, from the same status "Needs you" reads.
  const running = useSceneStore((s) => s.factoryStatus?.running?.running ?? null);
  const worked = useSceneStore(ticketsUnderWay);
  if (!can?.stopFloor) return null;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(next) => {
        if (next) setError(null);
        onOpenChange(next);
      }}
      title={STOP_FLOOR_WORDS.title}
      description={stopFloorDescription(running, worked)}
      confirmLabel={STOP_FLOOR_WORDS.verb}
      cancelLabel={STOP_FLOOR_WORDS.cancel}
      onConfirm={async () => {
        const r = await stopFloor(client);
        if (!r.ok) {
          setError(r.message);
          return false;
        }
        floorStopped?.();
        return true;
      }}
      error={error ? { title: STOP_FLOOR_WORDS.refused, message: error } : null}
    />
  );
}
