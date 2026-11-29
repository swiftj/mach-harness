/**
 * The one panel for a ticket stopped for a person, opened from its "Stopped" box on the Line, its item in
 * "Needs you" ("Unblock 6"), or its cell in the Floor's inspector. It says what stopped it in one
 * sentence and when (with the date), each failed item with its ID, its text and the verifier's or
 * reviewer's note, the rounds so far with their results and each time a person carried it on, the
 * findings file, and the decision.
 *
 * Where the Factory Floor can record decisions (M23) the decision is MACH's own list for the ticket, its
 * recommended option open: "Carry on with a fix", with an optional box for what the builder should do
 * differently. Elsewhere (the Simulation, or no run.py) the command to run in Claude Code.
 */
import { CommandLine, CopyPath } from "@mach/ui";
import { pathName, pathNameInline } from "../text/files";
import { useId, type ReactNode } from "react";
import { type CellState } from "../sim";
import { FreeText } from "../shell/inspector/FreeText";
import { UncheckedText } from "../text/UncheckedText";
import { unchecked } from "../text/unchecked";
import { When } from "../shell/When";
import { carriedOnTitle, carriedOnWords } from "../sim";
import { DecidePanel } from "../needs/Decide";
import type { NeedTicket } from "../needs/model";
import { roundResultWords, stoppedView, type StoppedView } from "./model";

function Part({ title, children, id }: { title: string; children: ReactNode; id?: string }) {
  return (
    <section className="mt-5" aria-labelledby={id}>
      <h4 id={id} className="mb-1.5 text-label text-ink-muted">
        {title}
      </h4>
      {children}
    </section>
  );
}

/** The findings file as a row: what it is ("Review findings, round 3: every failed item in full") and "Copy path". */
function FindingsFileRow({ path, lead }: { path: string; lead: boolean }) {
  return (
    <li className="flex flex-wrap items-center gap-x-2 gap-y-1 text-body-sm text-ink" data-stopped-findings-file={lead ? "" : undefined}>
      <span>
        {pathName(path)}
        {lead ? <span className="text-ink-muted">: every failed item in full</span> : null}
      </span>
      <CopyPath path={path} what={pathNameInline(path)} />
    </li>
  );
}

function Failed({ view }: { view: StoppedView }) {
  // No item listed, but a findings file recorded: the failed items are in it, said once, here.
  if (view.failed.length === 0 && view.findingsFile)
    return (
      <ul className="flex flex-col gap-1.5">
        <FindingsFileRow path={view.findingsFile} lead />
      </ul>
    );
  if (view.failed.length === 0) return <p className="text-body-sm text-ink-muted">No failed item is recorded for the round it stopped in.</p>;
  return (
    <>
      <ul className="flex flex-col divide-y divide-line rounded-sm border border-line" data-stopped-failed={view.failed.length}>
        {view.failed.map((f, i) => (
          <li key={`${f.id}/${i}`} className="grid grid-cols-[minmax(4rem,auto)_minmax(0,1fr)] gap-x-3 px-3 py-2">
            <span className="pt-px font-mono text-[13px] font-semibold text-factory-fail" translate="no" data-stopped-item={f.id}>
              {f.id}
            </span>
            <span className="min-w-0 text-body-sm">
              {f.from === "mach" ? (
                <>
                  {f.text ? (
                    <span className="block text-ink">
                      <UncheckedText text={f.text} />
                    </span>
                  ) : null}
                  {f.note ? (
                    <span className="mt-0.5 block border-l-2 border-line-strong pl-2 text-ink-muted">
                      <UncheckedText text={f.note} />
                    </span>
                  ) : null}
                  {!f.text && !f.note ? <span className="text-ink-muted">No words recorded.</span> : null}
                </>
              ) : f.from === "reviewer" ? (
                <>
                  <span className="block text-ink">
                    <FreeText field="findingTitle" text={f.title} />
                  </span>
                  <span className="block text-caption text-ink-muted">The {f.seat} reviewer, round {f.round}: a blocking finding</span>
                </>
              ) : (
                <>
                  {/* A failed check: its own words where recorded, and that it failed, once (never "not proven": it failed). */}
                  {f.title && unchecked(f.title, "verification check title") ? (
                    <span className="block text-ink">
                      <UncheckedText text={unchecked(f.title, "verification check title")!} />
                    </span>
                  ) : null}
                  {f.note && unchecked(f.note, "verification check note") ? (
                    <span className="mt-0.5 block border-l-2 border-line-strong pl-2 text-ink-muted">
                      <UncheckedText text={unchecked(f.note, "verification check note")!} />
                    </span>
                  ) : null}
                  <span className="block text-caption text-ink-muted">Failed in round {f.round}{!f.title && !f.note && view.findingsFile && i === 0 ? "; the verifier's words are in the findings below" : ""}.</span>
                </>
              )}
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}

function Rounds({ view }: { view: StoppedView }) {
  if (view.rounds.length === 0) return <p className="text-body-sm text-ink-muted">No round is recorded yet.</p>;
  return (
    <ol className="flex flex-col gap-1.5" data-stopped-rounds={view.rounds.length}>
      {view.rounds.map((g) =>
        g.kind === "carried-on" ? (
          <li key={g.key} className="rounded-sm border border-dashed border-factory-human bg-factory-human-soft px-3 py-1.5 text-body-sm" data-stopped-carried-on={g.carry.by ?? ""}>
            <span className="font-semibold text-ink">{carriedOnTitle(g.carry)}</span>
            <span className="text-ink-muted">
              {" "}
              · <When t={g.carry.at} />
            </span>
            <span className="block text-caption text-ink-muted">{carriedOnWords(g.carry)}</span>
          </li>
        ) : (
          <li key={g.key} className="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-x-2 text-body-sm">
            <span className="font-semibold text-ink">
              Round {g.reads}
            </span>
            <span className="text-ink">
              {roundResultWords(g)}
              {g.verification?.decidedAt ?? g.review?.decidedAt ? (
                <span className="text-ink-muted">
                  {" "}
                  · <When t={(g.review?.decidedAt ?? g.verification?.decidedAt) as number} />
                </span>
              ) : null}
            </span>
          </li>
        ),
      )}
    </ol>
  );
}

export function StoppedPanel({ ticketId, cell, sentence, at, need, live, stationSaid = false }: { ticketId: string; cell: CellState | null; sentence: string; at: number | null; need: NeedTicket | null; live: boolean; /** The pane around it already says where it stopped ("Stopped at Review"). */ stationSaid?: boolean }) {
  const view = stoppedView({ ticketId, cell, sentence, at, need });
  // The same ticket's panel may be drawn on the Line and in the Floor's inspector at once: ids of its own.
  const uid = useId();
  // A file MACH asks to read first that is the findings file is listed once (the records may give it from the ticket's folder, MACH from the project's).
  const showFirst = (need?.showFirst ?? []).filter((p) => p !== view.findingsFile && !(view.findingsFile && pathName(p) === pathName(view.findingsFile)));
  return (
    <div data-stopped-panel={ticketId}>
      <section aria-labelledby={`${uid}-stopped`}>
        <h4 id={`${uid}-stopped`} tabIndex={-1} data-stopped-heading="" className="mb-1.5 text-label text-ink-muted outline-none">
          What stopped it
        </h4>
        <p className="text-body-sm text-ink" data-stopped-sentence="">
          {view.sentence}
        </p>
        <p className="mt-1 text-caption text-ink-muted" data-stopped-when="">
          {view.at !== null ? (
            <>
              Stopped <When t={view.at} inline />
            </>
          ) : (
            "When it stopped is not recorded"
          )}
          {/* Where, said once here; the rounds are listed below, so the round is not repeated. */}
          {view.station && !stationSaid ? ` · at ${view.station}` : ""}
        </p>
      </section>
      <Part title="What failed" id={`${uid}-failed`}>
        <Failed view={view} />
      </Part>
      <Part title="Rounds" id={`${uid}-rounds`}>
        <Rounds view={view} />
      </Part>
      {/* The findings, named by what they are; the path only behind "Copy path", to open it in an editor. */}
      {/* The findings file is listed here unless "What failed" already gives it (no item listed). */}
      {(view.findingsFile && view.failed.length > 0) || showFirst.length ? (
        <Part title="Findings" id={`${uid}-findings`}>
          <ul className="flex flex-col gap-1.5">
            {[...(view.findingsFile && view.failed.length > 0 ? [view.findingsFile] : []), ...showFirst].map((p, i) => (
              <FindingsFileRow key={p} path={p} lead={i === 0 && Boolean(view.findingsFile) && view.failed.length > 0} />
            ))}
          </ul>
        </Part>
      ) : null}
      <div className="mt-5">
        {need ? (
          <DecidePanel key={need.ticketId} ticket={need} compact preselect />
        ) : (
          <section aria-label={`The decision on ${ticketId}`}>
            <h4 className="mb-1.5 text-label text-ink-muted">The decision</h4>
            <p className="text-body-sm text-ink">
              {live
                ? "Carry it on with a fix in Claude Code: MACH asks what the builder should do differently, and the builder takes it up again at the build step."
                : "In a real project, a person carries it on with a fix in Claude Code, and the builder takes it up again at the build step."}
            </p>
            <CommandLine className="mt-2" command={`/mach decide ${ticketId}`} purpose={`to decide on ${ticketId}`} />
          </section>
        )}
      </div>
    </div>
  );
}
