/**
 * A ticket's full record, station by station: every visit in the order it happened, who worked
 * there (the models recorded), how long it took and how that is known, what the station decided,
 * and what to look at, from which the Evidence Tracker is reached. Read only.
 */
import { Fragment, type ReactNode } from "react";
import { CommandLine, CopyPath, Dialog, DialogContent } from "@mach/ui";
import { approverName, STATION_NAMES, carriedOnTitle, carriedOnWords, HYPHENATED_WORDS, PersonWords, plainWords, quietAt, type CarriedOnState, type CellState, type StationVisit } from "../sim";
import { usePeopleVersion } from "../live/people";
import { useScene, useStore } from "../scene";
import { FreeText } from "../shell/inspector/FreeText";
import { visitStateWords } from "../shell/inspector/outcomes";
import { planWords } from "../shell/inspector/words";
import { duration } from "../shell/time";
import { When } from "../shell/When";
import { columnOf, LINE_STATIONS, refusedRound, reviewOfVisit, visitRoundWords, type LineRow } from "./model";
import { StatePill } from "./Marks";
import { costWords, modelWords } from "./words";
import { EpicLine } from "./Epic";

/** The models recorded for agents that worked on this visit (same station, started while it was open). */
function visitModels(cell: CellState, v: StationVisit): string | null {
  const names: string[] = [];
  for (const id of cell.agentOrder) {
    const a = cell.agents[id];
    if (!a || a.station !== v.station || a.startedAt < v.enteredAt || (v.leftAt !== null && a.startedAt > v.leftAt)) continue;
    const name = a.modelName ?? (a.meta.authority === "simulated" ? a.model : null);
    if (name) names.push(name);
  }
  return modelWords(names);
}

/** Who answered at the approval gate in a visit, by the name MACH recorded; "A person" when none is. */
function personOfVisit(cell: CellState, v: StationVisit): string {
  const review = cell.reviews.find((r) => r.round === v.round);
  const sentBack = Boolean(review?.humanSentBack) && !review?.humanApproval;
  return PersonWords(approverName(cell.ticketId, v.round, sentBack ? "sent-back" : "approved", (sentBack ? review?.humanSentBack : review?.humanApproval)?.by));
}

/**
 * What a visit decided, in words: the Worker column already names the person who answered at the approval
 * step, so the result never says "by a person" beside their name; a stage code reads as words ("Spec ready").
 */
function resultWords(v: StationVisit, ticketId: string): string {
  const o = v.outcomeWord ?? v.outcome ?? "";
  if (v.leftAt !== null && v.station === "human-approval" && /^sent[-_ ]?back$/i.test(o)) return "Sent back to the build station";
  if (v.leftAt !== null && v.station === "human-approval" && o === "approved") return "Approved";
  if (v.leftAt !== null && (o === "ESCALATE" || o === "escalated")) return "Stopped for a person";
  const w = visitStateWords(v, ticketId);
  return /^[A-Za-z]+(-[a-z]+)+$/.test(w) && !HYPHENATED_WORDS.has(w.toLowerCase()) ? plainWords(w.toLowerCase()) : w;
}

function visitTime(v: StationVisit, now: number, ticketId: string): string {
  if (v.interrupted) return "not continuous";
  // Open: measured to now while its records are live, to the last record once they are quiet (sim/now.ts quietAt).
  const quiet = quietAt(ticketId);
  if (v.leftAt === null) return quiet !== null ? `${duration(Math.max(0, quiet - v.enteredAt))} to the last record` : `${duration(now - v.enteredAt)} so far`;
  const ms = v.durationMs ?? v.leftAt - v.enteredAt;
  return v.unclosed ? `at most ${duration(ms)}` : duration(ms);
}

const linkClass = "text-left text-body-sm font-semibold text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2";

/** What to look at for one visit, from what the station recorded. */
function LookAt({ cell, v, onEvidence }: { cell: CellState; v: StationVisit; onEvidence: () => void }) {
  switch (v.station) {
    case "verify": {
      const run = cell.verifications.find((x) => x.round === v.round);
      const n = run ? run.checks.filter((c) => c.result !== "pending").length : 0;
      return (
        <button type="button" onClick={onEvidence} className={linkClass} data-open-evidence="">
          {n ? `${n} check${n === 1 ? "" : "s"} and their captured proof` : "The checks and their captured proof"}
        </button>
      );
    }
    case "review": {
      const round = reviewOfVisit(cell, v);
      if (!round) return <span className="text-ink-muted">no round recorded</span>;
      const blockers = round.findings.filter((f) => f.severity === "blocker" && !f.advisory);
      const advisory = round.findings.filter((f) => f.advisory).length;
      const rules = [...new Set(blockers.map((f) => f.rule).filter((r): r is string => Boolean(r)))];
      // A review that rejected or stopped the ticket has findings: none here means none reached this page, never "0 findings".
      if (round.findings.length === 0) {
        const decidedAgainst = round.outcome !== null && round.outcome !== "APPROVED" && round.outcome !== "AWAITING_HUMAN";
        return <span className="text-ink-muted">{decidedAgainst ? "its findings are not in the history held" : "no findings"}</span>;
      }
      return (
        <span className="text-ink">
          {round.findings.length} finding{round.findings.length === 1 ? "" : "s"}, {blockers.length ? `${blockers.length} blocking` : "none blocking"}
          {advisory ? `, ${advisory} advisory` : ""}
          {rules.length ? (
            <>
              {" "}
              (rules cited: <span className="font-mono text-[12.5px]">{rules.join(", ")}</span>)
            </>
          ) : null}
        </span>
      );
    }
    case "build": {
      if (!cell.tasks.length) return <span className="text-ink-muted">no task recorded</span>;
      const done = cell.tasks.filter((t) => t.doneAt !== null).length;
      const red = cell.tasks.filter((t) => t.kind === "test" && t.doneAt !== null).length;
      return (
        <span className="text-ink">
          {done} of {cell.tasks.length} tasks done; {red} test task{red === 1 ? "" : "s"} seen failing first
        </span>
      );
    }
    case "plan":
      return cell.plan ? <span className="text-ink">{planWords(cell.plan)}</span> : null;
    case "merge":
      if (v.outcomeWord === "landed-overlap") return <span className="text-ink">sent back to be verified and reviewed again: work that landed on main touches the same ground (no judging round used)</span>;
      return cell.merged ? (
        <span className="text-ink">
          merged as <span className="font-mono text-[12.5px]">{cell.merged.commit.slice(0, 10)}</span>
        </span>
      ) : (
        <span className="text-ink-muted">not merged</span>
      );
    default:
      return <span className="text-ink-muted">nothing more recorded</span>;
  }
}

function Cell({ children, className }: { children: ReactNode; className?: string }) {
  return <td className={`border-b border-line px-2 py-2 align-top ${className ?? ""}`}>{children}</td>;
}

/** A person's change to the ticket's rounds, as a row of the record: when, what, and what its next round reads. */
function CarriedRow({ c }: { c: CarriedOnState }) {
  return (
    <tr data-record-carried-on={c.outcome}>
      <Cell>
        <span className="font-semibold text-ink">A person</span>
      </Cell>
      <Cell> </Cell>
      <Cell className="whitespace-nowrap">
        <When t={c.at} precision="second" age={false} />
      </Cell>
      <Cell> </Cell>
      <Cell>{carriedOnTitle(c)}</Cell>
      <Cell>{carriedOnWords(c)}</Cell>
    </tr>
  );
}

export function TicketRecord({ row, now, onClose }: { row: LineRow | null; now: number; onClose: () => void }) {
  const store = useStore();
  const cell = useScene((s) => (row ? (s.cells[row.ticketId] ?? null) : null));
  // A person's answer names them once their name arrives (src/live/people.ts).
  usePeopleVersion();
  // The build station's refusal of another round is no visit of work: the ticket stopped where it was judged (as "Where the time went" leaves it out).
  const visits = cell ? cell.visits.filter((v) => columnOf(v.station) !== null && !refusedRound(v)) : [];
  const evidence = () => {
    if (!row) return;
    onClose();
    store.openEvidence(row.ticketId);
  };
  return (
    <Dialog open={row !== null} onOpenChange={(open) => (open ? undefined : onClose())}>
      {row ? (
        <DialogContent
          width="lg"
          className="max-w-[min(920px,calc(100vw-2rem))]"
          title={`${row.ticketId}: progress tracker`}
          description="Every station visit in the order it happened, who worked there, how long it took and what the station decided. Read only."
          data-line-record={row.ticketId}
        >
          <div className="pb-2">
            {row.title ? (
              <p className="text-body-lg font-semibold text-ink">
                <FreeText field="sliceTitle" text={row.title} />
              </p>
            ) : null}
            <EpicLine row={row} className="mt-1 block text-body-sm text-ink-muted" />
            <p className="mt-2 flex flex-wrap items-center gap-2 text-body-sm text-ink-muted">
              {/* The row's own word ("Building at the last record", "Sent back to Build"): the header and the row say one state. */}
        <StatePill state={row.state} label={row.state === "working" ? row.activity : row.state === "held" && row.word ? row.word : undefined} />
              <span>
                {/* A risk or a cost no record gives is left out. */}
                {row.risk ? `${row.risk} risk. ` : ""}Round {row.round ?? 1}.{row.cost ? ` Cost: ${costWords(row.cost)}.` : ""}
              </span>
            </p>
            <p className="mt-1 text-body-sm text-ink-muted" data-record-ids="">
              {row.smallChange ? <span data-small-change="">{row.smallChange.widened ? "Began as a small change and became a full slice. " : "A small change. "}</span> : null}
              {/* A Jira key and a change record only where there is one (a ticket at work has no change record yet). */}
              {row.jira ? (
                <>
                  Jira: <span className="font-mono text-[13px] text-ink">{row.jira}</span>.{" "}
                </>
              ) : null}
              {row.changeRecord ? (
                <>
                  Change record written. <CopyPath path={row.changeRecord} what="the change record" />
                </>
              ) : null}
            </p>
            {visits.length === 0 && cell?.runRecord?.outcome !== "abandoned" ? (
              <p className="mt-4 text-body-sm text-ink-muted">No station visit is recorded for this ticket yet.</p>
            ) : (
              <div className="mt-3 overflow-x-auto">
                <table className="w-full border-collapse text-body-sm" data-record-table="">
                  <thead>
                    <tr className="text-left text-label text-ink-muted">
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">Station</th>
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">Worker</th>
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">Started</th>
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">Time</th>
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">Result</th>
                      <th scope="col" className="border-b border-line-strong px-2 py-1.5 font-semibold">What to look at</th>
                    </tr>
                  </thead>
                  <tbody>
                    {visits.map((v, i) => {
                      const column = columnOf(v.station) as number;
                      // "again" only for a station visited before: a person's approval after the review is its first visit, not the review's again.
                      const again = visits.slice(0, i).some((x) => x.station === v.station);
                      // A person's change to the rounds, between the visits it came between.
                      const carried = (cell?.carriedOn ?? []).filter((c) => c.at <= v.enteredAt && (i === 0 || c.at > visits[i - 1]!.enteredAt));
                      return (
                        <Fragment key={`${v.station}-${v.enteredAt}-${i}`}>
                        {carried.map((c) => (
                          <CarriedRow key={c.eventId} c={c} />
                        ))}
                        <tr key={`${v.station}-${v.enteredAt}-${i}`}>
                          <Cell>
                            <span className="font-semibold text-ink">{v.station === "human-approval" ? STATION_NAMES["human-approval"] : v.station === "audit" ? "Readiness check" : LINE_STATIONS[column]!.name}</span>
                            {again ? <span className="ml-1.5 rounded-xs border border-factory-fail px-1 text-caption font-semibold text-factory-fail">again</span> : null}
                            <span className="block text-caption text-ink-subtle">{visitRoundWords(cell, v)}</span>
                          </Cell>
                          {/* The models seen at the visit; with none recorded, the station's own worker (never "not recorded" on row after row). */}
                          <Cell>{cell && v.station === "human-approval" && v.leftAt !== null ? personOfVisit(cell, v) : cell ? (visitModels(cell, v) ?? <span className="text-ink-muted">{v.station === "human-approval" ? "A person" : LINE_STATIONS[column]!.worker}</span>) : null}</Cell>
                          <Cell className="whitespace-nowrap">
                            <When t={v.enteredAt} precision="second" age={false} />
                          </Cell>
                          <Cell className="whitespace-nowrap tabular">{visitTime(v, now, cell?.ticketId ?? row.ticketId)}</Cell>
                          <Cell>{resultWords(v, cell?.ticketId ?? row.ticketId)}</Cell>
                          <Cell>{cell ? <LookAt cell={cell} v={v} onEvidence={evidence} /> : null}</Cell>
                        </tr>
                        </Fragment>
                      );
                    })}
                    {(cell?.carriedOn ?? [])
                      .filter((c) => c.at > (visits.at(-1)?.enteredAt ?? Number.NEGATIVE_INFINITY))
                      .map((c) => (
                        <CarriedRow key={c.eventId} c={c} />
                      ))}
                    {cell?.runRecord?.outcome === "abandoned" ? (
                      // How it ended, as cleanup's run record says, with when.
                      <tr data-record-abandoned="">
                        <Cell>
                          <span className="font-semibold text-ink">Abandoned</span>
                        </Cell>
                        <Cell>Clean-up station</Cell>
                        <Cell className="whitespace-nowrap">
                          <When t={cell.runRecord.at} precision="second" age={false} />
                        </Cell>
                        <Cell> </Cell>
                        <Cell>Abandoned</Cell>
                        <Cell>Its work was deleted when it was abandoned. Nothing of it was merged.</Cell>
                      </tr>
                    ) : null}
                  </tbody>
                </table>
              </div>
            )}
            <h4 className="mb-1 mt-5 text-label text-ink-muted">What it needs from you</h4>
            <p className="text-body-sm text-ink">{row.needs}</p>
            <CommandLine className="mt-2" command={row.command} purpose={`for ${row.ticketId}`} />
            {row.alsoCommand ? <CommandLine className="mt-1.5" command={row.alsoCommand} purpose={`also for ${row.ticketId}`} /> : null}
          </div>
        </DialogContent>
      ) : null}
    </Dialog>
  );
}
