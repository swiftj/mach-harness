import { useEffect, useState } from "react";
import { ArtifactId, Banner, Button, Dialog, DialogClose, DialogContent, Spinner, Text, toast } from "@mach/ui";
import type { Placeholders } from "@mach/ui/api";
import { useEngineAct } from "../../api/act";
import { reservedByWords } from "./sharing";

/**
 * "Make placeholders from reserved numbers" (0.53.0): earlier specs reserve IDs for deferred work. MACH lists the ones no
 * slice has yet (its sentence says when there are none), and makes a placeholder slice for each on the person's confirm,
 * in the epic of the spec that reserved it. No field of status says whether there are any, so the list is MACH's answer.
 */
export function PlaceholdersDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  // Listed again each time the dialog opens.
  return open ? <PlaceholderSteps onOpenChange={onOpenChange} /> : null;
}

function PlaceholderSteps({ onOpenChange }: { onOpenChange: (open: boolean) => void }) {
  const list = useEngineAct();
  const make = useEngineAct();
  const [found, setFound] = useState<Placeholders | null>(null);
  const run = list.run;

  useEffect(() => {
    void run("slice.placeholder", {}).then((answer) => setFound(answer));
  }, [run]);

  const confirm = async () => {
    const result = await make.run("slice.placeholder", { confirm: true });
    if (!result) return;
    toast({ tone: "success", title: result.made === 1 ? "Made 1 placeholder slice" : `Made ${result.made} placeholder slices`, description: result.note });
    onOpenChange(false);
  };

  const rows = found?.placeholders ?? [];
  const offer = Boolean(found?.needs_confirm && rows.length);
  return (
    <Dialog open onOpenChange={(next) => (make.pending ? undefined : onOpenChange(next))}>
      <DialogContent
        width="lg"
        title="Make placeholder slices from reserved numbers?"
        description="Earlier specs set numbers aside for work they deferred. A placeholder slice holds each number in the epic of the spec that reserved it, so the work is not lost. You can move them afterwards."
        footer={
          <>
            <DialogClose asChild>
              <Button disabled={make.pending}>{offer ? "Not now" : "Close"}</Button>
            </DialogClose>
            {offer ? (
              <Button variant="primary" loading={make.pending} onClick={() => void confirm()}>
                {rows.length === 1 ? "Make 1 placeholder slice" : `Make ${rows.length} placeholder slices`}
              </Button>
            ) : null}
          </>
        }
      >
        <div className="flex flex-col gap-4 pb-1">
          {list.pending && !found ? (
            <div role="status" className="flex items-center gap-2 text-body-sm text-ink-muted">
              <Spinner size="sm" />
              Looking for reserved numbers
            </div>
          ) : null}
          {list.shown ? (
            <Banner tone="danger" live="assertive" title={list.shown.title}>
              <span className="whitespace-pre-line">{list.shown.message}</span>
            </Banner>
          ) : null}
          {found ? (
            <div className="flex flex-col gap-3 rounded-md bg-surface-sunken px-4 py-3">
              {rows.length ? (
                <ul aria-label="Reserved numbers without a slice" className="flex flex-col gap-2">
                  {rows.map((row) => (
                    <li key={row.id} className="flex flex-col gap-0.5">
                      <span className="flex flex-wrap items-baseline gap-x-2">
                        <ArtifactId plain>{row.id}</ArtifactId>
                        <span className="break-words text-body-sm font-semibold text-ink">{row.feature}</span>
                      </span>
                      <span className="text-caption text-ink-muted">
                        {reservedByWords(row)}
                      </span>
                    </li>
                  ))}
                </ul>
              ) : null}
              <Text size="body-sm" tone="muted" className="max-w-reading whitespace-pre-line">
                {found.note}
              </Text>
            </div>
          ) : null}
          {make.shown ? (
            <Banner tone="danger" live="assertive" title={make.shown.title}>
              <span className="whitespace-pre-line">{make.shown.message}</span>
            </Banner>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  );
}
