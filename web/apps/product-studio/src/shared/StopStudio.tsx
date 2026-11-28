import { useState } from "react";
import { Button, ConfirmDialog } from "@mach/ui";
import { loadSession } from "../api/session";
import { canStopHost, requestHostStop, stoppedWords, type SessionLike } from "../api/hostStop";

/**
 * "Stop Product Studio", a quiet control at the foot of the "More" menu. It asks first, then stops the host; the page
 * is then replaced by the stopped page. Shown only when the host says the page may stop it.
 */
export function StopStudio({ session, onStopped }: { session: SessionLike | null | undefined; onStopped: () => void }) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!canStopHost(session)) return null;
  return (
    <>
      <Button variant="ghost" size="sm" className="mt-1 w-full justify-start" onClick={() => (setError(null), setOpen(true))}>
        Stop Product Studio
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title="Stop Product Studio?"
        description="Product Studio stops on this computer, and this page with it. Your drafts were saved as you wrote them; a reply the interviewer is still writing is stopped."
        confirmLabel="Stop Product Studio"
        tone="danger"
        error={error ? { title: "Product Studio did not stop", message: error } : null}
        onConfirm={async () => {
          const fresh = await loadSession().catch(() => null);
          const result = await requestHostStop(fresh ?? session);
          if (!result.ok) {
            setError(result.message);
            return false;
          }
          onStopped();
          return true;
        }}
      />
    </>
  );
}

/** What the page shows once Product Studio is stopped. */
export function StudioStopped({ session }: { session: SessionLike | null | undefined }) {
  return (
    <main className="flex min-h-screen items-center justify-center bg-canvas px-6">
      <p className="max-w-prose text-body text-ink">{stoppedWords(session)}</p>
    </main>
  );
}
