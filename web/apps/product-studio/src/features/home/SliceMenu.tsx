import { useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { CloudOff, Ellipsis, Share2, UserMinus, UserPlus, UserRound } from "lucide-react";
import { Banner, Button, ConfirmDialog, Dialog, DialogClose, DialogContent, Field, Input, Popover, PopoverContent, PopoverTrigger, toast, type StatusSliceRow } from "@mach/ui";
import { useEngineAct } from "../../api/act";
import {
  ASSIGN_ME_LABEL,
  ASSIGN_SOMEONE_LABEL,
  UNASSIGN_LABEL,
  UNSHARE_LABEL,
  loginOf,
  type ShareScope,
  type SliceMenu as Menu,
} from "./sharing";

/**
 * A slice's own acts on sharing (0.53.0), in a small menu at the end of its row: share it (or share it again), take it
 * off GitHub (confirmed first: it stays on this computer), and who is refining it. Assigning is never a lock: MACH's
 * note says what happened, and a warning or a problem stays beside the slice as a quiet note.
 */
export function SliceMenu({ slice, menu, onShare }: { slice: StatusSliceRow; menu: Menu; onShare: (scope: ShareScope) => void }) {
  const act = useEngineAct();
  const [open, setOpen] = useState(false);
  const [unsharing, setUnsharing] = useState(false);
  const [assigning, setAssigning] = useState(false);
  const trigger = useRef<HTMLButtonElement | null>(null);

  const items: Array<{ key: string; icon: ReactNode; label: string; hint?: string; run: () => void }> = [];
  if (menu.share) {
    items.push({
      key: "share",
      icon: <Share2 aria-hidden="true" />,
      label: menu.share,
      run: () => onShare({ kind: "slice", sliceId: slice.slice_id, title: slice.title, again: menu.share === "Share again" }),
    });
  }
  if (menu.unshare) items.push({ key: "unshare", icon: <CloudOff aria-hidden="true" />, label: UNSHARE_LABEL, run: () => setUnsharing(true) });
  if (menu.assignMe) {
    items.push({
      key: "me",
      icon: <UserRound aria-hidden="true" />,
      label: ASSIGN_ME_LABEL,
      hint: menu.assignShares ? "Shares it with your team first" : undefined,
      run: () => void assign("me"),
    });
  }
  if (menu.assignSomeone) items.push({ key: "someone", icon: <UserPlus aria-hidden="true" />, label: ASSIGN_SOMEONE_LABEL, run: () => setAssigning(true) });
  if (menu.unassign) items.push({ key: "unassign", icon: <UserMinus aria-hidden="true" />, label: UNASSIGN_LABEL, run: () => void unassign() });
  if (!items.length) return null;

  async function assign(to: string): Promise<boolean> {
    const result = await act.run("slice.assign", { slice_id: slice.slice_id, to });
    if (!result) return false;
    toast({ tone: result.on_github ? "success" : "info", title: result.on_github ? `Assigned ${result.slice_id}` : `Assigned ${result.slice_id} here only`, description: result.note });
    return true;
  }
  async function unassign() {
    const result = await act.run("slice.unassign", { slice_id: slice.slice_id });
    if (result) toast({ tone: "success", title: `Unassigned ${result.slice_id}`, description: result.note });
  }

  const moveFocus = (event: KeyboardEvent<HTMLDivElement>) => {
    const keys: Record<string, number> = { ArrowDown: 1, ArrowUp: -1 };
    if (!(event.key in keys) && event.key !== "Home" && event.key !== "End") return;
    const buttons = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
    if (!buttons.length) return;
    event.preventDefault();
    const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 : (at + (keys[event.key] ?? 0) + buttons.length) % buttons.length;
    buttons[next]?.focus();
  };

  // A refusal of "Assign to me" or "Unassign" (run straight from the menu) is said in MACH's words, quietly.
  const menuRefusal = !assigning && act.shown ? act.shown : null;

  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button ref={trigger} size="icon-sm" variant="ghost" aria-label={`More for ${slice.title}`} aria-haspopup="menu" loading={act.pending && !assigning}>
            <Ellipsis aria-hidden="true" />
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-64 p-2" aria-label={`Sharing and assigning ${slice.slice_id}`}>
          <div role="menu" tabIndex={-1} aria-label={`Sharing and assigning ${slice.title}`} className="flex flex-col gap-0.5" onKeyDown={moveFocus}>
            {items.map((item) => (
              <button
                key={item.key}
                type="button"
                role="menuitem"
                className="flex items-start gap-2.5 rounded-sm px-2 py-2 text-left text-body-sm text-ink hover:bg-surface-sunken focus-visible:bg-surface-sunken [&_svg]:mt-0.5 [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-ink-muted"
                onClick={() => {
                  setOpen(false);
                  item.run();
                }}
              >
                {item.icon}
                <span className="flex min-w-0 flex-col">
                  <span className="font-semibold">{item.label}</span>
                  {item.hint ? <span className="text-caption text-ink-muted">{item.hint}</span> : null}
                </span>
              </button>
            ))}
          </div>
        </PopoverContent>
      </Popover>
      {menuRefusal ? (
        <p role="status" className="basis-full text-caption text-danger-ink">
          {menuRefusal.title}: <span className="whitespace-pre-line text-ink">{menuRefusal.message}</span>
        </p>
      ) : null}

      <ConfirmDialog
        open={unsharing}
        onOpenChange={(next) => {
          setUnsharing(next);
          if (!next) act.reset();
        }}
        title={`Take ${slice.slice_id} off GitHub?`}
        description={`${slice.title} stays here, only on this computer. Its issue on GitHub is closed with a note saying so, and your team no longer sees it there. You can share it again whenever you want.`}
        confirmLabel={UNSHARE_LABEL}
        cancelLabel="Keep it shared"
        tone="danger"
        error={act.shown}
        focusAfter={() => trigger.current}
        onConfirm={async () => {
          const result = await act.run("unshare", { slice_id: slice.slice_id });
          if (!result) return false;
          toast({ tone: "success", title: `Took ${result.unshared} off GitHub`, description: result.note });
          return true;
        }}
      />
      <AssignDialog
        open={assigning}
        slice={slice}
        pending={act.pending}
        error={act.shown}
        onOpenChange={(next) => {
          if (act.pending) return;
          setAssigning(next);
          if (!next) act.reset();
        }}
        onAssign={async (login) => {
          if (await assign(login)) setAssigning(false);
        }}
      />
    </>
  );
}

/** "Assign to someone": a GitHub login, typed. Whether it is one is MACH's to say; its refusal stays here in its words. */
function AssignDialog({
  open,
  slice,
  pending,
  error,
  onOpenChange,
  onAssign,
}: {
  open: boolean;
  slice: StatusSliceRow;
  pending: boolean;
  error: { title: string; message: string } | null;
  onOpenChange: (open: boolean) => void;
  onAssign: (login: string) => Promise<void>;
}) {
  const [typed, setTyped] = useState("");
  const [missing, setMissing] = useState(false);
  const submit = async () => {
    const login = loginOf(typed);
    if (!login) {
      setMissing(true);
      return;
    }
    await onAssign(login);
  };
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next);
        if (!next) {
          setTyped("");
          setMissing(false);
        }
      }}
    >
      <DialogContent
        title={`Assign ${slice.slice_id} to someone?`}
        description={`Say who is refining ${slice.title}. Anyone can still open and change it; this only says who is on it.`}
        footer={
          <>
            <DialogClose asChild>
              <Button disabled={pending}>Not now</Button>
            </DialogClose>
            <Button variant="primary" loading={pending} onClick={() => void submit()}>
              {loginOf(typed) ? `Assign to @${loginOf(typed)}` : "Assign"}
            </Button>
          </>
        }
      >
        <form
          className="flex flex-col gap-4 pb-1"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <Field label="GitHub login" hint="Their GitHub login, such as octocat. A slice only on this computer is shared first." error={missing ? "Write their GitHub login." : undefined}>
            {/* The dialog's one field: typing starts here. */}
            {/* eslint-disable-next-line jsx-a11y/no-autofocus */}
            <Input autoFocus
              value={typed}
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => {
                setTyped(event.target.value);
                setMissing(false);
              }}
            />
          </Field>
          {error ? (
            <Banner tone="danger" live="assertive" title={error.title}>
              <span className="whitespace-pre-line">{error.message}</span>
            </Banner>
          ) : null}
        </form>
      </DialogContent>
    </Dialog>
  );
}
