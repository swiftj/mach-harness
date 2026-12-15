/**
 * Deciding on one ticket in the Factory Floor (design M23 4.2): what happened (MACH's own sentence, and
 * the words behind it as free text), the files to read first, then MACH's options as buttons, the
 * recommended one first and marked. Choosing an option shows what it does and asks for what it needs: a
 * reason in the person's own words (never prefilled or suggested), the test command, or an answer to each
 * open question. A decision that cannot be undone (approve, merge, abandon) is confirmed in a dialog first.
 * An option that needs a conversation shows the command to run in Claude Code. The person's name is asked
 * once, kept in this browser and shown beside the decision; left empty, MACH records the name Git has.
 *
 * MACH never holds a person back on another's account. Its warnings (another worker may still be on the ticket)
 * are shown above the options in the warning tone, and every option stays a normal choice. "Take it over" is
 * confirmed with MACH's own words for what happens to the other worker. While another decision on the project is
 * being recorded, a decision made here waits and is recorded after it ("Recording after another decision
 * finishes"); a decision someone else's made moot is said as information, with what is on offer now.
 *
 * Every decision is recorded by MACH (mach decide do, through the observer); this page records nothing.
 */
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Badge, Banner, Button, Checkbox, CommandLine, ConfirmDialog, CopyPath, Field, Input, Textarea, cn } from "@mach/ui";
import { pathName, pathNameInline } from "../text/files";
import { UncheckedText } from "../text/UncheckedText";
import { isUnchecked, uncheckedView, type UncheckedText as Unchecked } from "../text/unchecked";
import { notSaid } from "../text/same";
import { useNeeds, type Outcome, type Waiting } from "./context";
import { ABANDON, CARRY_ON, FROM_PR_MISSING, FROM_PR_WORDS, PARK, PARK_REASON_MAX, TAKES_WORDS, WAITING_WORDS, answersPayload, carryOnNext, confirmWords, decisionBody, missingInput, reviewWords, waitedWords, type AnswerDraft, type NeedOption, type NeedTicket, type TakesName } from "./model";
import { pullRequestWords } from "../tooling/model";
import { useSceneStore } from "../scene";

/** MACH's warnings for a ticket, above its options: read before deciding, never a reason an option is unavailable. */
export function Warnings({ warnings, className }: { warnings: readonly string[]; className?: string }) {
  if (warnings.length === 0) return null;
  return (
    <Banner tone="warning" title={warnings.length === 1 ? "Before you decide" : `Before you decide (${warnings.length})`} className={className}>
      <ul className="flex flex-col gap-0.5" data-decide-warnings="">
        {warnings.map((w) => (
          <li key={w}>{w}</li>
        ))}
      </ul>
    </Banner>
  );
}

/** A decision made here that waits for another one on the project: how long, and a way to stop waiting. */
export function WaitingLine({ waiting, onStop, className }: { waiting: Waiting; onStop: () => void; className?: string }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  return (
    <div role="status" className={cn("flex flex-wrap items-center gap-3 rounded-md border border-info-line bg-info-soft px-3 py-2.5", className)} data-decide-waiting="">
      <p className="min-w-0 flex-1 text-body-sm text-ink">
        {WAITING_WORDS} <span className="text-ink-muted">({waitedWords(now - waiting.since)})</span>. Nothing else is needed from you.
      </p>
      <Button variant="ghost" size="sm" onClick={onStop} data-decide-stop-waiting="">
        Stop waiting
      </Button>
    </div>
  );
}

/** What a decision made here answered, as MACH said it: the `now` sentence, a refusal, or the command a conversation needs. */
export function OutcomeLine({ outcome, ticket }: { outcome: Outcome | null | undefined; ticket: string }) {
  if (!outcome) return null;
  if (outcome.refusal) {
    return (
      <Banner tone="danger" title="Nothing was recorded" live="assertive" className="mt-3">
        <p className="whitespace-pre-line text-body-sm text-ink" data-decide-refusal="">
          {outcome.refusal}
        </p>
      </Banner>
    );
  }
  const d = outcome.decided;
  if (!d) return null;
  if (d.inConversation) {
    return (
      <div role="status" className="mt-3 rounded-md border border-line bg-surface-sunken px-3 py-2.5" data-decide-conversation="">
        {d.why ? <p className="text-body-sm text-ink">{d.why}</p> : null}
        <CommandLine className="mt-2" command={d.command ?? `/mach decide ${ticket}`} purpose={`to decide on ${ticket} in Claude Code`} />
      </div>
    );
  }
  if (d.alreadyDecided) {
    // Someone else's decision came first: information, with the options on offer now below it, never an error.
    return (
      <div role="status" className="mt-3 rounded-md border border-info-line bg-info-soft px-3 py-2.5" data-decide-already="">
        <p className="text-label text-info-ink">Decided already</p>
        <p className="mt-0.5 text-body-sm text-ink">{d.now ?? "Another decision on this ticket was recorded first."}</p>
      </div>
    );
  }
  return (
    <div role="status" className="mt-3 rounded-md border border-success-line bg-success-soft px-3 py-2.5" data-decide-now="">
      {d.now ? <p className="text-body-sm text-ink">{d.now}</p> : <p className="text-body-sm text-ink">Recorded.</p>}
      {d.option === CARRY_ON ? <CarryOnNext /> : null}
      {d.warnings.map((w) => (
        <p key={w} className="mt-1 text-body-sm text-warning-ink" data-decide-now-warning="">
          {w}
        </p>
      ))}
      {d.note ? <p className="mt-1 text-body-sm text-ink-muted">{d.note}</p> : null}
    </div>
  );
}

/** After a carry-on: who takes the ticket up next, from whether a Factory runs here now. */
function CarryOnNext() {
  const running = useSceneStore((s) => s.factoryStatus?.running?.running ?? null);
  return (
    <p className="mt-1 text-body-sm text-ink" data-decide-carry-on-next={running === null ? "unknown" : running ? "running" : "none"}>
      {carryOnNext(running)}
    </p>
  );
}

function NameField() {
  const { name, setName } = useNeeds();
  return (
    <Field label="Your name" optional hint="Recorded with your decision and kept in this browser. Left empty, MACH records the name Git has for you.">
      <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={120} autoComplete="name" data-decide-name="" />
    </Field>
  );
}

function Answers({ ticket, drafts, onChange }: { ticket: NeedTicket; drafts: Record<number, AnswerDraft>; onChange: (n: number, d: AnswerDraft) => void }) {
  return (
    <div className="mt-3 flex flex-col gap-4" data-decide-answers="">
      {ticket.questions.map((q) => {
        const d = drafts[q.n] ?? { mode: null, text: "" };
        const open = d.mode === "open";
        return (
          <fieldset key={q.n} className="flex flex-col gap-2 rounded-md border border-line px-3 py-2.5">
            <legend className="px-1 text-label text-ink">Question {q.n}</legend>
            <p className="text-body-sm text-ink">
              <UncheckedText text={q.text} />
            </p>
            {q.followUp ? (
              <p className="text-body-sm text-ink-muted">
                <UncheckedText text={q.followUp} />
              </p>
            ) : null}
            <Field label={`Your answer to question ${q.n}`}>
              <Textarea rows={3} value={open ? "" : d.text} disabled={open} onChange={(e) => onChange(q.n, { mode: e.target.value.trim() ? "answer" : null, text: e.target.value })} />
            </Field>
            <Checkbox label={`Leave question ${q.n} open`} checked={open} onCheckedChange={(v) => onChange(q.n, { mode: v === true ? "open" : d.text.trim() ? "answer" : null, text: d.text })} />
          </fieldset>
        );
      })}
    </div>
  );
}

/** The decision part of a ticket's panel: everything a person needs to decide here. */
export function DecidePanel({
  ticket,
  compact = false,
  preselect = false,
  open,
  said = [],
}: {
  ticket: NeedTicket;
  compact?: boolean;
  preselect?: boolean;
  /** The option open from the start, by key (a landed ticket's one choice), when it can be done here. */
  open?: string;
  /** What the panel around it already says (its title, "Why it is here"): not said again here. */ said?: readonly (string | null | undefined)[];
}) {
  const needs = useNeeds();
  // `preselect`: the recommended option is open from the start (a stopped ticket's "Carry on with a fix"), when it can be done here.
  const [chosen, setChosen] = useState<NeedOption | null>(() =>
    open ? (ticket.options.find((o) => o.key === open && o.canDo) ?? null) : preselect ? (ticket.options.find((o) => o.recommended && o.canDo) ?? null) : null,
  );
  const [fromPR, setFromPR] = useState(false);
  const [reason, setReason] = useState("");
  const [testCmd, setTestCmd] = useState("");
  const [takes, setTakes] = useState<Partial<Record<TakesName, string>>>({});
  const [drafts, setDrafts] = useState<Record<number, AnswerDraft>>({});
  const [checks, setChecks] = useState<readonly string[]>([]);
  const [problem, setProblem] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [dialogError, setDialogError] = useState<string | null>(null);
  const headingId = useId();
  const sendRef = useRef<HTMLButtonElement>(null);
  const outcome = needs.outcomes[ticket.ticketId];
  const waiting = needs.waiting[ticket.ticketId] ?? null;
  // Each sentence once on the panel: MACH's summary, the ticket's title, its reason and the words behind it are
  // shown only where they say something the panel (and the lines before them) has not said already.
  const lines = notSaid<{ readonly part: "summary" | "title" | "reason" | "detail"; readonly text: string | Unchecked }>(
    [
      { part: "summary", text: ticket.summary },
      ...(ticket.title ? [{ part: "title" as const, text: ticket.title }] : []),
      ...(ticket.reason ? [{ part: "reason" as const, text: ticket.reason }] : []),
      ...ticket.details.map((d) => ({ part: "detail" as const, text: d })),
    ],
    said,
    (l) => (isUnchecked(l.text) ? uncheckedView(l.text).full : String(l.text)),
  );
  const summaryShown = lines.some((l) => l.part === "summary");
  const quoted = lines.filter((l) => l.part !== "summary");
  const hasData = quoted.length > 0;

  const choose = (o: NeedOption) => {
    setChosen(o);
    setProblem(null);
    setDialogError(null);
  };
  const payload = useMemo(() => (chosen?.needsAnswers ? answersPayload(ticket.questions, drafts) : null), [chosen, ticket.questions, drafts]);

  const send = async (): Promise<boolean> => {
    if (!chosen) return false;
    setSending(true);
    try {
      const result = await needs.decide(ticket.ticketId, chosen.key, decisionBody(chosen, { name: needs.name, reason, testCmd, answers: payload?.answers ?? null, takes, checks, fromPR }));
      if (result.ok) {
        setChosen(null);
        setFromPR(false);
        setReason("");
        setTestCmd("");
        setTakes({});
        setDrafts({});
        setChecks([]);
        return true;
      }
      if ("stopped" in result && result.stopped) {
        // The person stopped waiting: nothing was recorded, their choice and words stay as they were.
        setConfirming(false);
        return false;
      }
      setDialogError(result.message);
      return false;
    } finally {
      setSending(false);
    }
  };

  const submit = () => {
    if (!chosen) return;
    const missing = missingInput(chosen, { reason, testCmd, checks, fromPR }) ?? (chosen.needsAnswers ? (payload?.problem ?? null) : null);
    setProblem(missing);
    if (missing) return;
    // Abandoning deletes work: it is confirmed here whatever MACH's list says.
    if (chosen.confirm || chosen.key === ABANDON) {
      setDialogError(null);
      setConfirming(true);
      return;
    }
    void send();
  };

  const confirm = chosen ? confirmWords(ticket.ticketId, chosen) : null;
  // A send-back that may use the review on the pull request: with neither the review nor a reason, it cannot be sent yet.
  const asksReviewOrReason = chosen !== null && chosen.canDo && chosen.needsReason && chosen.fromPR;
  const needsReviewOrReason = asksReviewOrReason && !fromPR && reason.trim() === "";
  const review = reviewWords(ticket);

  return (
    <section aria-labelledby={headingId} data-decide={ticket.ticketId}>
      <h4 id={headingId} className="mb-1.5 text-label text-ink-muted">
        {compact ? "The decision" : ticket.state === "parked" ? "What you can do" : "What it needs from you"}
      </h4>
      {compact || !summaryShown ? null : (
        <p className="text-body-sm text-ink" data-decide-summary="">
          {ticket.summary}
        </p>
      )}
      {hasData && !compact ? (
        <div className={cn("flex flex-col gap-1 border-l-2 border-line-strong pl-3", summaryShown && "mt-2")}>
          {quoted.map((l, i) => (
            <p key={i} className={cn("text-body-sm", l.part === "detail" ? "text-ink-muted" : "text-ink")}>
              {/* The ticket's title is named as such: an unlabelled quote reads as an instruction. */}
              {l.part === "title" ? <span className="text-ink-muted">The ticket: </span> : null}
              <UncheckedText text={l.text as Unchecked} />
            </p>
          ))}
        </div>
      ) : null}
      {ticket.question ? (
        // A worker's question to a person: shown here in full, with the issue it belongs to, so nobody has to look for it.
        <div className="mt-3" data-decide-question="">
          <p className="text-label text-ink-muted">The question</p>
          <blockquote className="mt-1 whitespace-pre-wrap border-l-2 border-line-strong pl-3 text-body-sm text-ink">
            <UncheckedText text={ticket.question} />
          </blockquote>
        </div>
      ) : null}
      {ticket.issue ? (
        <p className="mt-2 text-body-sm text-ink" data-decide-issue="">
          <a href={ticket.issue.url} target="_blank" rel="noreferrer noopener" className="font-semibold text-accent-ink underline underline-offset-2">
            Issue #{ticket.issue.number} on GitHub
          </a>
          <span className="text-ink-muted"> ({ticket.issue.repository}, opens in a new tab)</span>
        </p>
      ) : null}
      {review || ticket.pullRequest ? (
        // 0.51.0: a review from outside MACH. Who asked is never named here (the observer serves no names); the pull
        // request is linked as the Factory Floor links one elsewhere (tooling changes).
        <p className="mt-2 text-body-sm text-ink" data-decide-review="">
          {review ? <span>{review} </span> : null}
          {ticket.pullRequest ? (
            <>
              <a href={ticket.pullRequest} target="_blank" rel="noreferrer noopener" className="font-semibold text-accent-ink underline underline-offset-2" data-decide-pr="">
                {pullRequestWords(ticket.pullRequest)}
              </a>
              <span className="text-ink-muted"> (opens in a new tab)</span>
            </>
          ) : null}
        </p>
      ) : null}
      {ticket.showFirst.length > 0 && !compact ? (
        <div className="mt-3">
          <p className="text-body-sm text-ink">Read first:</p>
          {/* Each file named by what it is; its path only behind "Copy path", to open it in an editor. */}
          <ul className="mt-1 flex flex-col gap-1" data-decide-read-first="">
            {ticket.showFirst.map((p) => (
              <li key={p} className="flex flex-wrap items-center gap-x-2 gap-y-1 text-body-sm text-ink">
                <span>{pathName(p)}</span>
                <CopyPath path={p} what={pathNameInline(p)} />
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {ticket.note ? (
        // MACH's own note on what it offers now ("approval is not offered: ..."), so a missing option is explained.
        <p className="mt-2 text-body-sm text-ink-muted" data-decide-note="">
          {ticket.note}
        </p>
      ) : null}
      {ticket.sizeWords || ticket.planSizeWords ? (
        // 0.52.0: MACH's own sentence of how big the change (or the plan) is, so the choice is made knowing it.
        <p className="mt-2 text-body-sm text-ink" data-decide-size="">
          {ticket.planSizeWords ?? ticket.sizeWords}
        </p>
      ) : null}
      {ticket.split?.length ? (
        // MACH's proposed parts: a suggestion to choose from, never applied by itself.
        <div className="mt-2" data-decide-split="">
          <p className="text-body-sm text-ink-muted">MACH suggests these parts. You decide which requirements move.</p>
          <ul className="mt-1 list-none space-y-0.5 p-0 text-body-sm text-ink">
            {ticket.split.map((p) => (
              <li key={p.part}>
                Part {p.part}: <span className="font-mono text-code">{p.requirements.join(", ")}</span>
                <span className="text-ink-muted">
                  {" "}
                  ({p.tasks} {p.tasks === 1 ? "task" : "tasks"}, {p.productFiles} product {p.productFiles === 1 ? "file" : "files"})
                </span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      <OutcomeLine outcome={outcome} ticket={ticket.ticketId} />
      <Warnings warnings={ticket.warnings} className="mt-3" />
      {waiting ? <WaitingLine waiting={waiting} onStop={() => needs.stopWaiting(ticket.ticketId)} className="mt-3" /> : null}

      <div className="mt-3 flex flex-wrap gap-2" role="group" aria-label={`What to do with ${ticket.ticketId}`}>
        {ticket.options.filter((o) => o.key !== ABANDON).map((o) => (
          <Button
            key={o.key}
            size="sm"
            // The recommended option is the primary one.
            variant={o.recommended && chosen?.key !== o.key ? "primary" : "secondary"}
            className={cn(chosen?.key === o.key && "border-accent bg-accent-soft text-accent-ink ring-1 ring-accent")}
            aria-pressed={chosen?.key === o.key}
            onClick={() => choose(o)}
            data-decide-option={o.key}
            data-recommended={o.recommended ? "" : undefined}
          >
            {o.label}
            {o.recommended ? (
              // On the filled button the tag takes the button's own ink, so it can be read.
              <Badge tone="accent" outline className={cn("ml-1", chosen?.key !== o.key && "border-current bg-transparent text-current")}>
                Recommended
              </Badge>
            ) : null}
          </Button>
        ))}
      </div>
      {/* Abandoning is not one of the ways forward: it stands apart from them, quiet, on a line of its own,
          and is always confirmed in a dialog, so a slip of the hand deletes nothing. */}
      {ticket.options.some((o) => o.key === ABANDON) ? (
        <div className="mt-3 border-t border-line pt-2" data-decide-apart="">
          {ticket.options
            .filter((o) => o.key === ABANDON)
            .map((o) => (
              <Button key={o.key} size="sm" variant="ghost" className={cn("text-ink-muted", chosen?.key === o.key && "text-ink underline")} aria-pressed={chosen?.key === o.key} onClick={() => choose(o)} data-decide-option={o.key}>
                {o.label}
              </Button>
            ))}
        </div>
      ) : null}

      {chosen ? (
        <div className="mt-3 flex flex-col gap-3 rounded-md border border-line bg-surface-sunken px-3 py-3" data-decide-chosen={chosen.key}>
          <p className="text-body-sm text-ink">{chosen.does}</p>
          {!chosen.canDo ? (
            <>
              <p className="text-body-sm text-ink">This needs a conversation in Claude Code. Run this there:</p>
              <CommandLine command={ticket.decideCommand} purpose={`to decide on ${ticket.ticketId} in Claude Code`} />
            </>
          ) : (
            <>
              {chosen.needsReason ? (
                <Field
                  label={chosen.key === "answer" ? "Your answer, in your own words" : chosen.key === PARK ? "Why park it now? In your own words" : "Your reason, in your own words"}
                  optional={asksReviewOrReason && fromPR}
                >
                  <Textarea rows={3} value={reason} onChange={(e) => setReason(e.target.value)} maxLength={chosen.key === PARK ? PARK_REASON_MAX : 4000} data-decide-reason="" />
                </Field>
              ) : null}
              {asksReviewOrReason ? (
                <Checkbox label={FROM_PR_WORDS.label} description={FROM_PR_WORDS.hint} checked={fromPR} onCheckedChange={(v) => setFromPR(v === true)} data-decide-from-pr="" />
              ) : null}
              {chosen.needsTestCommand ? (
                <Field label="The command that runs the tests">
                  <Input value={testCmd} onChange={(e) => setTestCmd(e.target.value)} maxLength={1000} className="font-mono" spellCheck={false} />
                </Field>
              ) : null}
              {chosen.needsChecks ? (
                <fieldset className="flex flex-col gap-1.5" data-decide-checks>
                  <legend className="text-label text-ink-muted">The checks that are proven after release</legend>
                  {(ticket.unproven ?? []).map((id) => (
                    <Checkbox
                      key={id}
                      label={id}
                      checked={checks.includes(id)}
                      onCheckedChange={(v) => setChecks((prev) => (v === true ? [...prev.filter((c) => c !== id), id] : prev.filter((c) => c !== id)))}
                    />
                  ))}
                </fieldset>
              ) : null}
              {chosen.needsAnswers ? <Answers ticket={ticket} drafts={drafts} onChange={(n, d) => setDrafts((prev) => ({ ...prev, [n]: d }))} /> : null}
              {chosen.takes.map((name) => (
                <Field key={name} label={TAKES_WORDS[name].label} optional hint={TAKES_WORDS[name].hint}>
                  <Textarea rows={4} value={takes[name] ?? ""} onChange={(e) => setTakes((prev) => ({ ...prev, [name]: e.target.value }))} maxLength={TAKES_WORDS[name].max} data-decide-takes={name} />
                </Field>
              ))}
              <NameField />
              {problem ? (
                <p role="alert" className="text-body-sm text-danger-ink">
                  {problem}
                </p>
              ) : null}
              {needsReviewOrReason && !problem ? (
                <p className="text-body-sm text-ink-muted" data-decide-from-pr-hint="">
                  {FROM_PR_MISSING}
                </p>
              ) : null}
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  ref={sendRef}
                  disabled={needsReviewOrReason}
                  variant={chosen.key === "abandon" ? "danger" : "primary"}
                  size="sm"
                  loading={sending && !confirming}
                  onClick={submit}
                  data-decide-send=""
                  aria-label={chosen.key === CARRY_ON ? `${chosen.label}: ${ticket.ticketId}` : chosen.key === "abandon" ? `Abandon ${ticket.ticketId}, after you confirm` : undefined}
                >
                  {/* Abandoning: the button says what it does to which ticket, never the same words as the choice that opened it. */}
                  {chosen.key === CARRY_ON ? chosen.label : chosen.key === "abandon" ? `Abandon ${ticket.ticketId}…` : `${chosen.label}: ${ticket.ticketId}`}
                </Button>
                <Button variant="ghost" size="sm" onClick={() => setChosen(null)} disabled={sending}>
                  Cancel
                </Button>
              </div>
            </>
          )}
        </div>
      ) : null}

      {chosen && confirm ? (
        <ConfirmDialog
          open={confirming}
          onOpenChange={(open) => setConfirming(open)}
          title={confirm.title}
          description={confirm.description}
          confirmLabel={confirm.verb}
          cancelLabel="Cancel"
          tone={confirm.tone}
          onConfirm={send}
          error={dialogError ? { title: "Nothing was recorded", message: dialogError } : null}
          focusAfter={() => document.querySelector<HTMLElement>(`[data-decide="${CSS.escape(ticket.ticketId)}"] [data-decide-option]`)}
        >
          {chosen.needsReason && reason.trim() ? (
            <p className={cn("border-l-2 border-line-strong pl-3 text-body-sm italic text-ink")}>{reason}</p>
          ) : null}
          {waiting ? <WaitingLine waiting={waiting} onStop={() => needs.stopWaiting(ticket.ticketId)} className="mt-3" /> : null}
        </ConfirmDialog>
      ) : null}
    </section>
  );
}
