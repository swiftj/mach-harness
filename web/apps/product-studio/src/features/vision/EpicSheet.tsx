import { useState, type FormEvent } from "react";
import { Banner, Button, Field, Input, Sheet, SheetClose, SheetContent, Text, toast, type Epic, type StatusEpicRow, HintAction } from "@mach/ui";
import { useEngineAct } from "../../api/act";
import { CriteriaList, ScopeFields } from "./EpicFields";
import { cleanCriteria, epicAddArgs, epicSetArgs, scopeValuesOf, type ScopeValues } from "./scope";

/**
 * Acceptance criteria the app has seen this visit (from epic.add and epic.set results). Engines from
 * M5 wave 3 report them in `status`; this is the fallback for older ones.
 */
const criteriaSeen = new Map<string, string[]>();
export const knownCriteria = (epicId: string) => criteriaSeen.get(epicId) ?? null;
const remember = (epic: Epic) => criteriaSeen.set(epic.epic_id, epic.acceptance_criteria);

export type EpicSheetState = { mode: "add" } | { mode: "edit"; epic: StatusEpicRow } | null;

export function EpicSheet({ state, onClose }: { state: EpicSheetState; onClose: () => void }) {
  // A fresh body for every opening (its fields start from the epic), kept mounted with the last
  // state while it closes, so the sheet can hand focus back to whatever opened it.
  const [last, setLast] = useState<NonNullable<EpicSheetState> | null>(state);
  const [generation, setGeneration] = useState(0);
  if (state && state !== last) {
    setLast(state);
    setGeneration((g) => g + 1);
  }
  const shown = state ?? last;
  return (
    <Sheet open={state !== null} onOpenChange={(open) => !open && onClose()}>
      {shown ? <EpicSheetBody key={generation} state={shown} onClose={onClose} /> : null}
    </Sheet>
  );
}

function EpicSheetBody({ state, onClose }: { state: NonNullable<EpicSheetState>; onClose: () => void }) {
  const act = useEngineAct();
  const editing = state?.mode === "edit" ? state.epic : null;
  const known = editing ? (editing.acceptance_criteria ?? knownCriteria(editing.epic_id)) : null;
  const [title, setTitle] = useState(editing?.title ?? "");
  const [criteria, setCriteria] = useState<string[]>(known?.length ? known : [""]);
  const [replaceCriteria, setReplaceCriteria] = useState(state.mode === "add" || Boolean(known));
  const [scope, setScope] = useState<ScopeValues>(scopeValuesOf(editing));
  const [errors, setErrors] = useState<Record<string, string>>({});

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const list = cleanCriteria(criteria);
    const next: Record<string, string> = {};
    if (!title.trim()) next.title = "Give the epic a title a stakeholder would recognise.";
    if (replaceCriteria && !list.length) next.criteria = "Add at least one criterion that says when this capability is done.";
    setErrors(next);
    if (Object.keys(next).length) return;
    // MACH's scope notes, when it gives any, are information: the epic is saved either way, and the notes stay under
    // its title wherever it is shown.
    const said = (notes: string[] | undefined, fallback: string) => (notes?.length ? notes.join(" ") : fallback);
    if (!editing) {
      const result = await act.run("epic.add", epicAddArgs(title, criteria, scope));
      if (!result) return;
      remember(result.epic);
      toast({ tone: "success", title: `Added ${result.epic.epic_id}`, description: said(result.scope_notes, result.epic.title) });
    } else {
      const result = await act.run("epic.set", epicSetArgs(editing, { title, criteria: replaceCriteria ? criteria : null, scope }));
      if (!result) return;
      remember(result.epic);
      toast({ tone: "success", title: `Saved ${result.epic.epic_id}`, description: said(result.scope_notes, result.epic.title) });
    }
    onClose();
  };

  return (
      <SheetContent
        onEscapeKeyDown={(e) => act.pending && e.preventDefault()}
        onPointerDownOutside={(e) => act.pending && e.preventDefault()}
        width={480}
        title={editing ? `Edit ${editing.epic_id}` : "Add an epic"}
        description={
          editing ? "Changes are saved to your draft." : "A capability that several slices of intent will deliver."
        }
        footer={
          <>
            <SheetClose asChild>
              <Button disabled={act.pending}>Cancel</Button>
            </SheetClose>
            <Button variant="primary" type="submit" form="epic-form" loading={act.pending}>
              {editing ? "Save epic" : "Add epic"}
            </Button>
          </>
        }
      >
        <form id="epic-form" onSubmit={submit} noValidate className="flex flex-col gap-6">
          <Field label="Title" hint="An outcome a stakeholder can see, with its scope in the title." error={errors.title}>
            <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="For example, Team membership" />
          </Field>
          {replaceCriteria ? (
            <CriteriaList
              criteria={criteria}
              onChange={setCriteria}
              hint="Each says something that must be true when this epic is completed."
              error={errors.criteria}
            />
          ) : (
            <div className="flex flex-col items-start gap-2 rounded-md bg-surface-sunken px-4 py-3">
              <Text size="body-sm">The current acceptance criteria are kept as they are.</Text>
              <Text size="body-sm" tone="muted">
                This screen cannot show them yet. Writing new criteria replaces the whole list.
              </Text>
              <Button size="sm" onClick={() => setReplaceCriteria(true)}>
                Write new criteria
              </Button>
            </div>
          )}
          <ScopeFields values={scope} onChange={setScope} />
          {act.shown ? (
            <Banner tone="danger" live="assertive" title={act.shown.title} actions={act.shown.hint ? <HintAction hint={act.shown.hint} /> : undefined}>
              <span className="whitespace-pre-line">{act.shown.message}</span>
            </Banner>
          ) : null}
        </form>
      </SheetContent>
  );
}
