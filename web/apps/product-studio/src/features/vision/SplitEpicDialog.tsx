import { useEffect, useRef, useState } from "react";
import { Scissors } from "lucide-react";
import { ArtifactId, Banner, Button, Checkbox, Dialog, DialogClose, DialogContent, DialogTrigger, Field, HintAction, Input, toast, type Status, type StatusEpicRow } from "@mach/ui";
import type { EpicSplit } from "@mach/ui/api";
import { useEngineAct } from "../../api/act";
import { ActWords } from "../../shared/ActWords";
import { CriteriaList, ScopeFields } from "./EpicFields";
import { actWords, slicesOfEpic, splitArgs, splitProblems, splitTitle, splitWarnings, type ScopeValues } from "./scope";

/**
 * "Split this epic" (0.52.0): a new epic, named here, takes the slices the person ticks; the rest stay. MACH's warning
 * for each ticked slice that has one is shown before the person confirms; it never stops them. What MACH said
 * afterwards is shown in its words.
 */
export function SplitEpicDialog({ epic, status, size = "sm" }: { epic: StatusEpicRow; status: Status; size?: "sm" | "md" }) {
  const act = useEngineAct();
  const [open, setOpen] = useState(false);
  const [title, setTitle] = useState("");
  const [criteria, setCriteria] = useState<string[]>([""]);
  const [scope, setScope] = useState<ScopeValues>({ for: "", demo: "" });
  const [ticked, setTicked] = useState<string[]>([]);
  const [problems, setProblems] = useState<ReturnType<typeof splitProblems>>({});
  const [split, setSplit] = useState<EpicSplit | null>(null);
  const done = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    if (split) done.current?.focus();
  }, [split]);

  const slices = slicesOfEpic(status, epic.epic_id);
  if (!slices.length) return null;
  const warnings = splitWarnings(slices, ticked);

  const reset = () => {
    setTitle("");
    setCriteria([""]);
    setScope({ for: "", demo: "" });
    setTicked([]);
    setProblems({});
    setSplit(null);
    act.reset();
  };
  const change = (next: boolean) => {
    if (act.pending) return;
    setOpen(next);
    if (!next) reset();
  };
  const tick = (sliceId: string, on: boolean) => {
    // Kept in the epic's order, whatever order they were ticked in.
    const next = new Set(ticked);
    if (on) next.add(sliceId);
    else next.delete(sliceId);
    setTicked(slices.map((s) => s.slice_id).filter((id) => next.has(id)));
    if (on) setProblems((was) => (was.title ? { title: was.title } : {}));
  };

  const confirm = async () => {
    const form = { title, criteria, scope, slices: ticked };
    const found = splitProblems(form);
    setProblems(found);
    if (found.title || found.slices) return;
    const result = await act.run("epic.split", splitArgs(epic.epic_id, form));
    if (!result) return;
    if (actWords(result).more) {
      setSplit(result);
      return;
    }
    toast({ tone: "success", title: splitTitle(result), description: result.note });
    setOpen(false);
    reset();
  };

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogTrigger asChild>
        <Button size={size === "sm" ? "sm" : undefined} variant="ghost">
          <Scissors aria-hidden="true" />
          Split this epic
        </Button>
      </DialogTrigger>
      {split ? (
        <DialogContent
          width="lg"
          title={splitTitle(split)}
          description={`${split.epic.title} now holds the slices you moved; the rest stay in ${split.from_epic.title}.`}
          footer={
            <DialogClose asChild>
              <Button ref={done} variant="primary">
                Done
              </Button>
            </DialogClose>
          }
        >
          <div className="pb-1">
            <ActWords words={actWords(split)} />
          </div>
        </DialogContent>
      ) : (
        <DialogContent
          width="lg"
          title={`Split ${epic.epic_id}: ${epic.title}?`}
          description="This makes a new epic and moves the slices you tick into it. The slices you leave stay where they are."
          footer={
            <>
              <DialogClose asChild>
                <Button disabled={act.pending}>Not now</Button>
              </DialogClose>
              <Button variant="primary" loading={act.pending} onClick={() => void confirm()}>
                Split {epic.epic_id}
              </Button>
            </>
          }
        >
          <div className="flex flex-col gap-6 pb-1">
            <Field label="Title of the new epic" hint="An outcome a stakeholder can see, with its scope in the title." error={problems.title}>
              <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="For example, Invite teammates to a team space" />
            </Field>
            <fieldset className="flex flex-col gap-2" aria-describedby={problems.slices ? "split-slices-problem" : undefined}>
              <legend className="text-label text-ink">Slices to move to the new epic</legend>
              <p className="-mt-0.5 text-body-sm text-ink-muted">Tick at least one. The ones you leave stay in {epic.title}.</p>
              <ul className="flex flex-col gap-2 pt-1">
                {slices.map((slice) => (
                  <li key={slice.slice_id}>
                    <Checkbox
                      checked={ticked.includes(slice.slice_id)}
                      onCheckedChange={(value) => tick(slice.slice_id, value === true)}
                      label={
                        <span className="inline-flex flex-wrap items-baseline gap-x-2">
                          <span>{slice.title}</span>
                          <ArtifactId plain>{slice.slice_id}</ArtifactId>
                        </span>
                      }
                    />
                  </li>
                ))}
              </ul>
              {problems.slices ? (
                <p id="split-slices-problem" className="text-body-sm text-danger-ink">
                  {problems.slices}
                </p>
              ) : null}
            </fieldset>
            {/* MACH's sentence for each ticked slice that has one, before the person confirms; splitting still goes ahead on their word. */}
            {warnings.length ? (
              <Banner tone="warning" title={warnings.length === 1 ? "Before you move it" : "Before you move them"}>
                <ul className="flex flex-col gap-1.5">
                  {warnings.map((w) => (
                    <li key={w.sliceId}>
                      <span className="font-semibold">{w.title}</span> <ArtifactId plain>{w.sliceId}</ArtifactId>
                      <span className="block whitespace-pre-line">{w.warning}</span>
                    </li>
                  ))}
                </ul>
              </Banner>
            ) : null}
            <CriteriaList
              criteria={criteria}
              onChange={setCriteria}
              hint="Each says something that must be true when the new epic is completed."
              optional
            />
            <ScopeFields values={scope} onChange={setScope} />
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
