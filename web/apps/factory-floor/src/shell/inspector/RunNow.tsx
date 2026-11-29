/**
 * The inspector with nothing selected: the run now. What chapter this is (simulation) or
 * the latest landmark (real history), the latest significant moment, the connection (live), what is
 * working now, who is waiting and why, and the counts so far, from received facts only.
 */
import { useMemo } from "react";
import { agentsAtWork, floorCounts, newestMoment, holdOf, isKnown, parkedWords, ref, streamObservationOf, ticketNow, type CellStage } from "../../sim";
import { useScene, useSceneStore } from "../../scene";
import { ActorGlyph, CellGlyph, SliceGlyph } from "../glyphs";
import { indexFor, lastAtOrBefore, momentText, quotingKindOf } from "../history";
import { usePeopleVersion } from "../../live/people";
import { ConnectionFacts } from "../SourceBadge";
import { ACTOR_WORDS, schedulerLook, ticketLook, timecodeInline } from "../vocab";
import { When } from "../When";
import { mayBeUnderReported, recordedCost } from "./anatomies";
import { Facts, RefLink, RefList, Section } from "./parts";
import { FreeText, KindWords } from "./FreeText";
import { sliceTitle } from "./words";
import { dollars } from "../../text/money";

/**
 * A recorded reason's first clause, for a row in a list ("Waiting for its design mocks"): what it
 * waits for, without the record's detail (a folder, a file), which the slice's own pane gives in full.
 */
const plural = (n: number, one: string, many = `${one}s`): string => `${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;

function firstClause(text: string | null | undefined): string {
  const t = String(text ?? "").trim();
  const cut = t.search(/:\s/);
  return cut > 8 ? t.slice(0, cut) : t;
}

export function RunNow() {
  const index = useSceneStore(indexFor);
  const source = useSceneStore((s) => s.source);
  const connection = useSceneStore((s) => s.connection);
  const chapter = useSceneStore((s) => lastAtOrBefore(indexFor(s).landmarks, s.now));
  const moment = useSceneStore((s) => lastAtOrBefore(indexFor(s).moments, s.now));
  const log = useSceneStore((s) => s.log);
  usePeopleVersion();
  // A key per cell (stage and how many agents work): the list re-renders when one of those changes,
  // not on every tool call.
  const cellKey = useScene((s) =>
    Object.values(s.cells)
      .sort((a, b) => a.openedAt - b.openedAt)
      // The station at work now (an open visit) says what it is doing; the stage alone lags it ("Built" while verifying).
      // Agents at work only while the ticket's records are live (sim/now.ts agentsAtWork): none on a quiet ticket.
      .map((c) => `${c.ticketId}:${c.stage}:${agentsAtWork(c)}:${c.visits.some((v) => v.leftAt === null) && c.station ? c.station : ""}`)
      .join("|"),
  );
  const slices = useScene((s) => s.slices);
  const project = useScene((s) => s.project);
  const attention = useScene((s) => s.supervisor.attention);
  // M6.6 D2: the supervisor's holds, by slice or ticket: a held slice says so, with its recorded words.
  const holds = useScene((s) => s.supervisor.holds);
  const cellList = useMemo(() => (cellKey ? cellKey.split("|").map((k) => k.split(":") as [string, CellStage, string, string]) : []), [cellKey]);
  const waiting = Object.values(slices).filter((s) => s.scheduler === "waiting-on-dependency" || s.scheduler === "eligible");
  const n = chapter ? index.landmarks.indexOf(chapter) + 1 : 0;
  // Real history says one latest moment: a landmark ("SYN-6 merged") or a significant moment, whichever came last.
  const latestIsLandmark = Boolean(chapter && (!moment || moment.id === chapter.id || chapter.t >= moment.t));
  // The newest record the page holds (real history), and the latest significant moment when that is another.
  const newest = useSceneStore((s) => (s.source === "simulation" ? null : newestMoment(s.log)));
  const significant: { readonly id: string; readonly t: number } | null = latestIsLandmark && chapter ? chapter : moment;
  return (
    <div>
      <div className="px-5 pb-4 pt-5">
        <p className="text-caption text-ink-subtle">{source === "simulation" ? "Nothing selected. The run now." : "Nothing selected. What has been received."}</p>
        {chapter && index.storyboard ? (
          <>
            <p className="mt-3 text-caption text-ink-subtle tabular">
              Chapter {n} of {index.landmarks.length}, from <When t={chapter.t} inline />
            </p>
            <h2 className="mt-0.5 font-sans text-title-3 font-bold text-ink">
              <KindWords kind={chapter.eventType} text={momentText(log, { id: chapter.id, text: chapter.title })} />
            </h2>
            {chapter.summary ? <p className="mt-1.5 text-body-sm text-ink-muted">{chapter.summary}</p> : null}
          </>
        ) : newest ? (
          // Real history: the newest record the page holds, by the order the top bar's "last record" reads.
          <>
            <p className="mt-3 text-caption text-ink-subtle tabular">Latest, <When t={newest.t} inline /></p>
            <h2 className="mt-0.5 font-sans text-title-3 font-bold text-ink">
              <KindWords kind={quotingKindOf(log, newest)} text={momentText(log, newest)} />
            </h2>
          </>
        ) : null}
        {!index.storyboard && newest && significant && significant.id !== newest.id ? (
          // The latest significant moment (a landmark or a major moment, whichever is later), when the newest record is a smaller one.
          <div className="mt-4 border-l-2 border-factory-select pl-3">
            <p className="font-mono text-[11px] text-ink-subtle tabular">Latest significant moment, <When t={significant.t} inline /></p>
            <p className="mt-0.5 text-body-sm text-ink">
              {latestIsLandmark && chapter ? (
                <KindWords kind={chapter.eventType} text={momentText(log, { id: chapter.id, text: chapter.title })} />
              ) : moment ? (
                <KindWords kind={quotingKindOf(log, moment)} text={momentText(log, moment)} />
              ) : null}
            </p>
          </div>
        ) : null}
        {index.storyboard && moment && moment.id !== chapter?.id ? (
          <div className="mt-4 border-l-2 border-factory-select pl-3">
            <p className="font-mono text-[11px] text-ink-subtle tabular">Latest significant moment, <When t={moment.t} inline /></p>
            <p className="mt-0.5 text-body-sm text-ink">
              <KindWords kind={source === "simulation" ? null : quotingKindOf(log, moment)} text={momentText(log, moment)} />
            </p>
          </div>
        ) : null}
        {!chapter && !moment && !newest && source !== "simulation" ? <p className="mt-3 text-body-sm text-ink-muted">No significant moment has been received yet.</p> : null}
      </div>
      {connection ? (
        <Section title="Connection">
          <ConnectionFacts connection={connection} />
        </Section>
      ) : null}
      {project.id ? (
        <Section title="Project">
          <RefList>
            {/* The project's own pane: its name, its integration branch and the Factory's state on it. */}
            <RefLink to={ref.project(project.id)} detail={project.integrationBranch || undefined}>
              {project.name || project.id}
            </RefLink>
          </RefList>
        </Section>
      ) : null}
      <Section title="Tickets">
        {cellList.length ? (
          <RefList>
            {cellList.map(([ticketId, stage, working, station]) => (
              <CellRow key={ticketId} ticketId={ticketId} stage={stage} working={Number(working)} station={station || null} />
            ))}
          </RefList>
        ) : (
          <p className="text-body-sm text-ink-muted">No ticket is open yet.</p>
        )}
      </Section>
      {waiting.length || Object.keys(attention).length ? (
        <Section title="Waiting">
          <RefList>
            {Object.entries(attention).map(([id, a]) => (
              <RefLink key={id} to={ref.gate(`${id}/human-approval`)} glyph={<CellGlyph size={18} state="human" />} detail="Waiting for a person">
                <span className="font-mono text-[12px]">{id}</span> {parkedWords(a.code) ?? <FreeText field="personNeeded" text={firstClause(a.reason)} expandable={false} />}
              </RefLink>
            ))}
            {waiting.map((s) => {
              const hold = holdOf(holds, s);
              const look = hold ? { label: "Held by the supervisor", state: "waiting" as const, mark: undefined } : schedulerLook(s.scheduler);
              return (
                <div key={s.id}>
                  <RefLink to={ref.slice(s.id)} glyph={<SliceGlyph size={18} state={look.state} mark={look.mark} />} detail={look.label}>
                    {/* A slice with no title of its own is named by its id, once (never "SLICE-002 SLICE-002"). */}
                    <span className="font-mono text-[12px]">{s.id}</span>
                    {sliceTitle(s) ? <span className="text-ink-muted"> <FreeText field="sliceTitle" text={sliceTitle(s)} expandable={false} /></span> : null}
                  </RefLink>
                  {hold ? (
                    <p className="mb-1 ml-8 text-caption text-ink-subtle">
                      <FreeText field="heldWhy" text={hold.why} />
                    </p>
                  ) : s.reasons[0] ? (
                    <p className="mb-1 ml-8 text-caption text-ink-subtle">
                      <FreeText field="waitReason" text={firstClause(s.reasons[0])} />
                    </p>
                  ) : null}
                </div>
              );
            })}
          </RefList>
        </Section>
      ) : null}
      <Actors />
      {source === "simulation" ? <RunCounts /> : <ReceivedCounts />}
    </div>
  );
}


/** The run's counts change with nearly every event, so they render on their own. */
function RunCounts() {
  const counters = useScene((s) => s.counters);
  return (
    <>
      <Section title="So far">
        <Facts
          facts={[
            ["Agents", `${counters.agentsActive} working, ${counters.agentsStarted} started`],
            ["Tool calls", `${counters.toolCallsActive} running, ${counters.toolCalls} made`],
            ["Artifacts", `${counters.artifacts}, of which ${counters.commits} commits`],
            ["Test runs", counters.testRuns],
            ["Checks", `${counters.checksPassed} passed, ${counters.checksFailed} failed`],
            ["Review rounds", `${counters.reviewRounds}; ${plural(counters.blockers, "blocking finding")}, ${plural(counters.notes, "note")}`],
            ["People", `${counters.humanApprovals} approval${counters.humanApprovals === 1 ? "" : "s"}`],
            ["Landed", `${counters.merged} merged, ${counters.integrated} integrated`],
            ["Cost", `${dollars(counters.costUsd)} (simulated)`],
            ["Events", counters.events],
          ]}
        />
      </Section>
    </>
  );
}

/**
 * Real history's counts, from received facts only: what each count is made of is said, and what no
 * record says is "Not recorded" (never 0). Workflow agents' tool calls are their reported counts.
 */
function ReceivedCounts() {
  const counters = useScene((s) => s.counters);
  // The tickets' counts from one pass over the tickets the page holds (sim/now.ts floorCounts), as the Floor and the Line say them.
  const counts = useScene(floorCounts);
  const executions = useScene((s) => s.executions);
  const cells = useScene((s) => s.cells);
  const events = useSceneStore((s) => s.cursor);
  const { perCall, counted, countOnly, cost, costed, under } = useMemo(() => {
    let perCallN = 0;
    let countedN = 0;
    let countOnlyN = 0;
    for (const cell of Object.values(cells)) {
      for (const id of cell.agentOrder) {
        const a = cell.agents[id];
        if (!a) continue;
        if (a.observation === "count-only") {
          countOnlyN += 1;
          countedN += a.toolCallCount ?? 0;
        } else perCallN += a.toolCalls.length;
      }
    }
    let total = 0;
    let costedN = 0;
    let underAny = false;
    for (const x of Object.values(executions)) {
      const c = recordedCost(x);
      if (c === null) continue;
      total += c;
      costedN += 1;
      underAny = underAny || mayBeUnderReported(x);
    }
    return { perCall: perCallN, counted: countedN, countOnly: countOnlyN, cost: total, costed: costedN, under: underAny };
  }, [cells, executions]);
  const executionCount = Object.keys(executions).length;
  // Executions whose agents could not be observed (D7): their agents are not in the count.
  const unobserved = useScene((s) => Object.keys(s.executions).filter((id) => streamObservationOf(s, id).state === "not-observed").length);
  return (
    <Section title="Counts">
      <Facts
        facts={[
          ["Events", `${events.toLocaleString("en-GB")} received`],
          // Each count once (sim/now.ts floorCounts), each saying what it counts, so two never read as one.
          ["Factory runs", `${counts.runsWorking} at work now${counts.places !== null ? ` (at most ${counts.places} at once)` : ""}, ${counts.runsSeen} recorded`],
          ["Tickets", `${counts.inLine} in the line: ${counts.ticketsWorking} at work now, ${counts.needPerson} waiting for a person${counts.needPersonSlices ? `; and ${plural(counts.needPersonSlices, "slice")} waiting for a person before it is a ticket` : ""}`],
          ["Agents", `${counts.agentsWorking} at work now, ${counters.agentsStarted.toLocaleString("en-GB")} started in the records loaded${unobserved ? `; not observed in ${unobserved} of ${counts.runsSeen} Factory run${counts.runsSeen === 1 ? "" : "s"}` : ""}`],
          ["Tool calls", countOnly ? `${perCall.toLocaleString("en-GB")} observed one by one; ${counted.toLocaleString("en-GB")} reported as counts by ${countOnly.toLocaleString("en-GB")} workflow agent${countOnly === 1 ? "" : "s"}` : `${perCall.toLocaleString("en-GB")} observed`],
          ["Review rounds", `${counts.reviewRounds} across the tickets held, with ${plural(counts.blockingFindings, "blocking finding")}`],
          ["People", `${counts.approvalsByPerson} approval${counts.approvalsByPerson === 1 ? "" : "s"}${counts.sentBackByPerson ? `; ${counts.sentBackByPerson} sent back to the build station` : ""}`],
          ["Landed", `${counts.merged} merged, ${counts.finished} finished`],
          // A cost no record gives is left out, not said to be missing.
          costed
            ? [
                "Cost",
                <span key="c">
                  {dollars(cost)} recorded, over {costed} of {executionCount} execution{executionCount === 1 ? "" : "s"}
                  {under ? <span className="block text-caption text-warning-ink">May be under-reported: the record says so for at least one execution.</span> : null}
                </span>,
              ]
            : null,
        ]}
      />
    </Section>
  );
}

function CellRow({ ticketId, working }: { ticketId: string; stage: CellStage; working: number; station: string | null }) {
  // Where the ticket is and what is happening to it: the one reading every view says (sim/now.ts).
  const now = useScene((s) => (s.cells[ticketId] ? ticketNow(s, s.cells[ticketId]!) : null));
  const look = now ? ticketLook(now) : { label: "", state: "idle" as const };
  const label = look.label;
  const title = useScene((s) => {
    const cell = s.cells[ticketId];
    if (!cell) return "";
    return isKnown(cell.meta, "title") ? cell.title : (s.slices[cell.sliceId]?.title ?? "");
  });
  return (
    <RefLink to={ref.cell(ticketId)} glyph={<CellGlyph size={20} state={look.state} />} detail={working ? `${label}, ${working} agent${working === 1 ? "" : "s"} at work` : label}>
      <span className="font-mono text-[12px]">{ticketId}</span> <span className="text-ink-muted"><FreeText field="sliceTitle" text={title} expandable={false} /></span>
    </RefLink>
  );
}

/** The two actors that are not agents: the line supervisor and the scheduler, with how often and when they last acted. */
function Actors() {
  const actors = useScene((s) => s.actors);
  return (
    <Section title="Actors">
      <RefList>
        {(["supervisor", "scheduler"] as const).map((id) => {
          const a = actors[id];
          return (
            <RefLink key={id} to={ref.actor(id)} glyph={<ActorGlyph actor={id} size={20} />} detail={a.lastActedAt !== null ? `Acted ${a.acts.toLocaleString("en-GB")} time${a.acts === 1 ? "" : "s"}, last at ${timecodeInline(a.lastActedAt)}` : "Not in the records loaded"}>
              {ACTOR_WORDS[id].role}
            </RefLink>
          );
        })}
      </RefList>
    </Section>
  );
}
