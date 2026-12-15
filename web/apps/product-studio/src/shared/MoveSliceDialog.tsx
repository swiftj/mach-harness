import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { FolderInput } from "lucide-react";
import { Banner, Button, Dialog, DialogClose, DialogContent, DialogTrigger, HintAction, RadioGroup, Text, plural, toast } from "@mach/ui";
import type { SliceMoveToEpic } from "@mach/ui/api";
import { useEngineAct } from "../api/act";
import { useStatus } from "../api/store";
import { actWords, isMoveToEpic, moveTargets, moveToEpicArgs, moveWarningOf } from "../features/vision/scope";
import { ActWords } from "./ActWords";

/**
 * "Move to another epic" (0.52.0): the person chooses an open epic other than the slice's own. When MACH has a warning
 * for moving this slice, its sentence is shown before the person confirms; otherwise the one click moves it. The slice
 * goes last in the epic chosen. What MACH said afterwards is shown in its words: a toast for its note alone, the dialog's
 * last step when it said more (a warning, the Jira note).
 */
export function MoveSliceDialog({ sliceId, onDone, variant = "ghost" }: { sliceId: string; onDone?: () => void; variant?: "ghost" | "secondary" }) {
  const status = useStatus().data;
  const act = useEngineAct();
  const [open, setOpen] = useState(false);
  const [chosen, setChosen] = useState<string | null>(null);
  const [missing, setMissing] = useState(false);
  const [moved, setMoved] = useState<SliceMoveToEpic | null>(null);
  const done = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    if (moved) done.current?.focus();
  }, [moved]);

  const slice = status?.slices.find((s) => s.slice_id === sliceId);
  if (!status || !slice) return null;
  const targets = moveTargets(status, slice);
  const warning = moveWarningOf(slice);
  const titleOf = (epicId: string) => status.epics.find((e) => e.epic_id === epicId)?.title ?? epicId;

  const reset = () => {
    setChosen(null);
    setMissing(false);
    setMoved(null);
    act.reset();
  };
  const change = (next: boolean) => {
    if (act.pending) return;
    setOpen(next);
    if (next) return;
    if (moved) onDone?.();
    reset();
  };

  const move = async () => {
    if (!chosen) {
      setMissing(true);
      return;
    }
    const result = await act.run("slice.move", moveToEpicArgs(sliceId, chosen));
    if (!result) return;
    if (isMoveToEpic(result) && actWords(result).more) {
      setMoved(result);
      return;
    }
    toast({ tone: "success", title: `Moved ${result.moved} to ${result.epic_id}`, description: result.note });
    setOpen(false);
    reset();
    onDone?.();
  };

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogTrigger asChild>
        <Button variant={variant}>
          <FolderInput aria-hidden="true" />
          Move to another epic
        </Button>
      </DialogTrigger>
      {moved ? (
        <DialogContent
          width="lg"
          title={`Moved ${moved.moved} to ${moved.epic_id}`}
          description={`${slice.title} is now in ${titleOf(moved.epic_id)}, after the slices already there.`}
          footer={
            <DialogClose asChild>
              {/* The confirming button is gone; focus moves to the one way out. */}
              <Button ref={done} variant="primary">
                Done
              </Button>
            </DialogClose>
          }
        >
          <div className="pb-1">
            <ActWords words={actWords(moved)} />
          </div>
        </DialogContent>
      ) : (
        <DialogContent
          width="lg"
          title={`Move ${sliceId} to another epic?`}
          description={`${slice.title} leaves ${titleOf(slice.epic_id)} and goes after the slices already in the epic you choose.`}
          footer={
            <>
              <DialogClose asChild>
                <Button disabled={act.pending}>Not now</Button>
              </DialogClose>
              {targets.length ? (
                <Button variant="primary" loading={act.pending} onClick={() => void move()}>
                  {chosen ? `Move to ${chosen}` : "Move the slice"}
                </Button>
              ) : null}
            </>
          }
        >
          <div className="flex flex-col gap-4 pb-1">
            {targets.length ? (
              <RadioGroup
                legend="The epic to move it to"
                columns={1}
                value={chosen}
                onValueChange={(value) => {
                  setChosen(value);
                  setMissing(false);
                }}
                error={missing ? "Choose the epic to move it to." : undefined}
                options={targets.map((epic) => ({
                  value: epic.epic_id,
                  label: epic.title,
                  description: `${epic.epic_id} · ${epic.counts.total ? plural(epic.counts.total, "slice") : "no slices yet"}`,
                }))}
              />
            ) : (
              <div className="flex flex-col items-start gap-2 rounded-md bg-surface-sunken px-4 py-3">
                <Text size="body-sm">There is no other open epic to move it to.</Text>
                <Text size="body-sm" tone="muted">
                  Add the epic it belongs in on Vision, then move this slice from here.
                </Text>
                <Button size="sm" asChild>
                  <Link to="/vision" state={{ focus: "epics" }} onClick={() => setOpen(false)}>
                    Add an epic on Vision
                  </Link>
                </Button>
              </div>
            )}
            {/* MACH's sentence for moving this slice, before the person confirms; moving still goes ahead on their word. */}
            {warning && targets.length ? (
              <Banner tone="warning" title="Before you move it">
                <span className="whitespace-pre-line">{warning}</span>
              </Banner>
            ) : null}
            {act.shown ? (
              <Banner tone="danger" live="assertive" title={act.shown.title} actions={act.shown.hint ? <HintAction hint={act.shown.hint} /> : undefined}>
                <span className="whitespace-pre-line">{act.shown.message}</span>
              </Banner>
            ) : null}
          </div>
        </DialogContent>
      )}
    </Dialog>
  );
}
