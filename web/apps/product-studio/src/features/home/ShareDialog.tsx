import { useEffect, useRef, useState } from "react";
import { Banner, Button, Dialog, DialogClose, DialogContent, Spinner, Text, describeError, toast } from "@mach/ui";
import type { SharePreview, ShareResult } from "@mach/ui/api";
import { client } from "../../api/client";
import { useEngineAct } from "../../api/act";
import { asError } from "../../api/store";
import { SharingNotes } from "./SharedParts";
import {
  SHARE_AGAIN_LABEL,
  SHARE_DESCRIPTION,
  SHARE_LABEL,
  confirmNeeded,
  nothingToShare,
  previewCounts,
  shareArgs,
  shareTitle,
  shareWords,
  type ShareScope,
} from "./sharing";

type Look = { kind: "reading" } | { kind: "preview"; preview: SharePreview } | { kind: "unread"; title: string; message: string };

/**
 * Sharing with the team (0.53.0): the whole plan, one epic or one slice. The dialog first shows MACH's preview (how many
 * epics and slices, MACH's sentence) and shares on the person's confirm; more than 20 new issues are shared only because
 * they confirmed after reading the count. A share that stopped part way shows MACH's sentence and "Share again"; any other
 * refusal stays in the dialog in MACH's words. What MACH said afterwards is a toast, or the dialog's last step when it
 * warned.
 */
export function ShareDialog({ scope, onClose }: { scope: ShareScope | null; onClose: () => void }) {
  // A fresh dialog, and a fresh preview, each time it opens for a scope.
  if (!scope) return null;
  return <ShareSteps key={JSON.stringify(shareArgs(scope))} scope={scope} onClose={onClose} />;
}

function ShareSteps({ scope, onClose }: { scope: ShareScope; onClose: () => void }) {
  const act = useEngineAct();
  const [look, setLook] = useState<Look>({ kind: "reading" });
  const [done, setDone] = useState<ShareResult | null>(null);
  const closeButton = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    client
      .op("share.preview", shareArgs(scope), controller.signal)
      .then((preview) => setLook({ kind: "preview", preview }))
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        const error = asError(cause);
        const { title, message } = error.kind === "refused" ? { title: "Not shared", message: error.message } : describeError(error);
        setLook({ kind: "unread", title, message });
      });
    return () => controller.abort();
  }, [scope]);

  useEffect(() => {
    if (done) closeButton.current?.focus();
  }, [done]);

  const stopped = act.error?.kind === "refused" && act.error.hint?.kind === "share_stopped";
  const preview = look.kind === "preview" ? look.preview : null;
  const empty = preview ? nothingToShare(preview) : false;

  const change = (open: boolean) => {
    if (act.pending || open) return;
    onClose();
  };

  const share = async () => {
    if (!preview) return;
    const result = await act.run("share", { ...shareArgs(scope), ...(confirmNeeded(preview) ? { confirm: true } : {}) });
    if (!result) return;
    if (!result.shared) {
      // MACH wrote nothing: it asks for the person's word on a larger count. The new preview says it.
      setLook({ kind: "preview", preview: result });
      return;
    }
    const words = shareWords(result);
    if (words.more) {
      setDone(result);
      return;
    }
    toast({ tone: "success", title: "Shared with your team", description: result.note });
    onClose();
  };

  const confirmLabel = stopped ? SHARE_AGAIN_LABEL : scope.kind === "slice" && scope.again ? SHARE_AGAIN_LABEL : SHARE_LABEL;

  if (done) {
    const words = shareWords(done);
    return (
      <Dialog open onOpenChange={change}>
        <DialogContent
          width="lg"
          title="Shared with your team"
          description="Your team can see and refine these drafts on GitHub. Nothing is marked ready."
          footer={
            <DialogClose asChild>
              <Button ref={closeButton} variant="primary">
                Done
              </Button>
            </DialogClose>
          }
        >
          <div className="flex flex-col gap-3 pb-1">
            <Text size="body-sm" className="max-w-reading whitespace-pre-line">
              {words.note}
            </Text>
            <SharingNotes notes={words.warned} />
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={change}>
      <DialogContent
        width="lg"
        title={shareTitle(scope)}
        description={SHARE_DESCRIPTION}
        footer={
          <>
            <DialogClose asChild>
              <Button disabled={act.pending}>{empty || look.kind === "unread" ? "Close" : "Not now"}</Button>
            </DialogClose>
            {preview && !empty ? (
              <Button variant="primary" loading={act.pending} onClick={() => void share()}>
                {confirmLabel}
              </Button>
            ) : null}
          </>
        }
      >
        <div className="flex flex-col gap-4 pb-1">
          {look.kind === "reading" ? (
            <div role="status" className="flex items-center gap-2 text-body-sm text-ink-muted">
              <Spinner size="sm" />
              Reading what GitHub already holds
            </div>
          ) : null}
          {look.kind === "unread" ? (
            <Banner tone="danger" live="assertive" title={look.title}>
              <span className="whitespace-pre-line">{look.message}</span>
            </Banner>
          ) : null}
          {preview ? <PreviewWell preview={preview} /> : null}
          {stopped && act.error ? (
            <Banner tone="warning" live="assertive" title="Sharing stopped part way">
              <span className="whitespace-pre-line">{act.error.message}</span>
            </Banner>
          ) : act.shown ? (
            <Banner tone="danger" live="assertive" title={act.shown.title}>
              <span className="whitespace-pre-line">{act.shown.message}</span>
            </Banner>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** MACH's counts and its sentence, before anything is written. */
function PreviewWell({ preview }: { preview: SharePreview }) {
  const counts = previewCounts(preview);
  return (
    <div className="flex flex-col gap-2 rounded-md bg-surface-sunken px-4 py-3">
      {counts.length ? (
        <ul aria-label="What sharing makes on GitHub" className="flex flex-wrap gap-x-6 gap-y-1">
          {counts.map((line) => (
            <li key={line} className="text-body font-semibold tabular text-ink">
              {line}
            </li>
          ))}
        </ul>
      ) : null}
      <Text size="body-sm" tone="muted" className="max-w-reading whitespace-pre-line">
        {preview.note}
      </Text>
      <SharingNotes notes={preview.skipped.map((s) => `${s.slice_id}: ${s.reason}`)} />
    </div>
  );
}
