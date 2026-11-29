/**
 * Flow & Bottlenecks: the Factory Flow drawing of the belt, a selected station's visits, the ranking
 * of where measured time went, waits by kind, and work in parallel against the recorded limit.
 * Selecting a station (in the drawing or the ranking) narrows the station detail and the slowest
 * visits to it and marks it in the ranking; a chip says so and removes it.
 */
import { useMemo } from "react";
import { contributorKey, groupedKey, groupedPairKey, type Station } from "../../contract";
import { bottleneckRanking, groupOf, histogramBins, peakWords, transitionKind, type StationLoad } from "../../model/charts";
import { count, coverageText, durationText, p50Text, p90Text, pct, plural } from "../../model/format";
import { durationShows } from "../../model/sample";
import { DurationHistogram, LogNote, RangeRows, RankTable, StepPanels } from "../charts";
import { FlowDiagram, STATION_WORDS, type FlowStationFacts } from "../charts/Flow";
import { Announce, AreaFrame, ChartFrame, Chip, NotRecorded, Readout, rowMissing, SectionHead, useAnalytics } from "../kit";
import type { FlowProps } from "../types";
import { NothingYet } from "./shared";
import { RefList } from "./RefList";
import { useSceneStore } from "../../../scene";
import { analyticsStationOf } from "../../../scene/analytics";
import { pickedVisitOf, selectEntity } from "../../../shell/inspector/entity";
import { kindOf } from "../../../shell/vocab";
import type { AnyRef, VisitEntity } from "../../../sim";
import { visitPlace, visitPlaceWords } from "../../model/visitPlace";
import { cappedCount, cappedText, countOr } from "../../model/capped";
import { groomSplit, tooFewWords, widenedWords } from "../../model/groomSplit";

/**
 * The station visit selected when Analytics was opened (I-12): the one selection the store holds,
 * read here, never a second one. "station|ms|ticket|round", a string so the
 * selector is stable; ms is empty when the visit has no measured length. Null for anything else.
 */
function useCameFromVisit(): { station: Station; ms: number | null; ticketId: string; round: number } | null {
  const key = useSceneStore((s) => {
    if (s.source === "simulation" || !s.selection) return null;
    const scene = s.log.sceneAt(s.now);
    const picked = pickedVisitOf(scene, s.selection);
    const own = kindOf(s.selection as AnyRef) === "visit" ? (selectEntity(scene, s.selection as AnyRef) as VisitEntity | null) : null;
    const v = picked ?? own;
    const station = v ? analyticsStationOf(v.station) : null;
    return v && station ? `${station}|${v.durationMs ?? ""}|${v.ticketId}|${v.round}` : null;
  });
  if (!key) return null;
  const [station, ms, ticketId, round] = key.split("|");
  return { station: station as Station, ms: ms ? Number(ms) : null, ticketId: ticketId ?? "", round: Number(round) };
}

/** A move in the table, in words: onward, back to build to revise, or off the line. */
const MOVE_WORDS: Readonly<Record<string, string>> = { forward: "onward", revise: "back to build, to revise", exit: "left the line" };

export function Flow(props: FlowProps) {
  return (
    <AreaFrame id="flow" title="Flow and bottlenecks" intro="Where time goes between dispatch and merge, measured from each ticket's station history. Waits are shown apart from work." props={props}>
      {() => <FlowBody station={props.station} setStation={props.onStation} />}
    </AreaFrame>
  );
}

function FlowBody({ station, setStation }: { station: Station | null; setStation(s: Station | null): void }) {
  const { snapshot: s, density } = useAnalytics();
  const t = s.totals;
  const c1 = s.grouped[groupedKey("C1", "station")];
  const x2 = s.grouped[groupedKey("X2", "station")];
  const loads = useMemo(() => bottleneckRanking(c1), [c1]);
  const cameFrom = useCameFromVisit();
  const missing = rowMissing(t.C1);
  if (density === "empty") return <NothingYet about="No ticket has entered a station in this window. Flow is read from each ticket's station history:" />;
  const facts: Partial<Record<Station, FlowStationFacts>> = {};
  for (const g of c1?.groups ?? []) {
    const st = g.key as Station;
    const page = s.contributors[contributorKey("C1", "station", st)];
    facts[st] = { visits: g.denominator ?? 0, p50: g.p50_ms ?? null, totalMs: g.numerator ?? 0, refusals: groupOf(x2, st)?.numerator ?? 0, open: countOr(g.basis_counts?.open, page, (c) => c.value === null).n };
  }
  // Open waits: the metric's own basis count; read from the (capped) list only when the reply has none, then said as a lower bound.
  const w3Open = countOr(t.W3?.basis_counts?.open, s.contributors.W3, (c) => c.value === null);
  const focus: Station = station ?? (loads[0]?.station as Station | undefined) ?? "build";
  const chip = station ? <Chip label="Station" value={STATION_WORDS[station]} onRemove={() => setStation(null)} /> : null;

  return (
    <>
      {cameFrom ? <CameFrom visit={cameFrom} group={groupOf(c1, cameFrom.station)} why={missing ? (t.C1?.null_reason ?? missing.why) : null} /> : null}
      <div className="an-readouts">
        <Readout row={t.C3} label="Dispatch to merge" drill={{ key: "C3", title: "Product tickets, dispatch to merge", unit: "ms" }} />
        <Readout row={t.C4} label="Ready to integration" drill={{ key: "C4", title: "Slices, from ready to integration", unit: "ms" }} />
        <Readout row={t.C2} label="Station visits per ticket" />
        <Readout row={t.X2} label="Gate refusals" />
      </div>

      <section className="an-section">
        <SectionHead title="Factory Flow" question="Recorded moves between stations, with each station's median visit.">
          {chip}
        </SectionHead>
        {missing ? (
          t.C1?.status === "unavailable" ? (
            <NotRecorded title={missing.title} what={missing.why} why="Station visits are recorded per station, risk and app type." state="unavailable" />
          ) : (
            <NotRecorded title="Station visits are not recorded for this history" what="No ticket in this window kept a station history, so MACH recorded no station entries, exits or moves between them." why="Stations record a ticket's history from MACH 0.6 onward. Delivery, waits, cost and finished tickets are still shown in the other areas." />
          )
        ) : (
          <ChartFrame
            chart="flow-diagram"
            title="Moves between stations"
            question="Select a station to read its visits below; the arrows move between stations."
            summary={`Recorded moves between stations. ${s.transitions.filter((x) => transitionKind(x) === "revise").reduce((n, x) => n + x.count, 0)} moves went back to build to revise.${station ? ` ${STATION_WORDS[station]} is selected.` : ""}`}
            table={{ columns: [{ label: "From" }, { label: "To" }, { label: "Moves", num: true }, { label: "Tickets", num: true }, { label: "What it was" }], rows: s.transitions.map((x) => [STATION_WORDS[x.from], STATION_WORDS[x.to], count(x.count), count(x.tickets), MOVE_WORDS[transitionKind(x)] ?? transitionKind(x)]) }}
            foot="Each station shows its median measured visit and how many visits were measured. Line width is the number of recorded moves between two stations, not the path of any one ticket. Where a count does not fit beside its line it is left out of the drawing; every count is in the hover card and the table. Red loops go back to build after a failed verification or a rejected review. The bar in each station is its share of measured station time; ⊘ counts gate refusals."
          >
            <FlowDiagram transitions={s.transitions} facts={facts} loads={loads} selected={station} onSelect={setStation} humanFacts={{ waits: t.W3?.denominator_value ?? 0, p50: t.W3?.p50_ms ?? null, open: w3Open.n, openAtLeast: w3Open.atLeast }} />
          </ChartFrame>
        )}
      </section>

      {missing ? null : (
        <div className="an-grid-2">
          <section className="an-section">
            <Announce on={station}>{`${focus === "human" ? STATION_WORDS.human : `${STATION_WORDS[focus]} station`} selected; its figures follow the flow.`}</Announce>
            <SectionHead title={focus === "human" ? STATION_WORDS.human : `${STATION_WORDS[focus]} station`} question={station ? "Selected in the flow." : "The station holding the most measured time; select another in the flow or the ranking."} />
            {focus === "human" ? <HumanDetail /> : <StationDetail station={focus} />}
          </section>
          <section className="an-section">
            <SectionHead title="Where measured time went" />
            <ChartFrame
              chart="flow-ranking"
              title="Total measured time by station"
              question="Each station's visits added together, so one slow visit cannot outrank a station that held dozens. Sort by any column; select a row to read that station."
              summary={loads.map((l) => `${STATION_WORDS[l.station]} ${pct(l.share)}`).join(", ")}
              table={{ columns: [{ label: "Station" }, { label: "Share", num: true }, { label: "Total", num: true }, { label: "Visits", num: true }, { label: "Median", num: true }, { label: "Mean", num: true }], rows: loads.map((l) => [STATION_WORDS[l.station], pct(l.share), durationText(l.totalMs), count(l.visits), durationText(l.p50), durationText(l.visits ? l.totalMs / l.visits : null)]) }}
              foot="Measured visits only: a visit cut by an interrupted execution or still open has no measured duration and is listed, not counted. The median leads because visit times are skewed; the mean is beside it."
            >
              <RankTable<StationLoad>
                caption="Total measured time by station"
                rows={loads}
                rowKey={(l) => l.station}
                rowName={(l) => `${STATION_WORDS[l.station]}: ${durationText(l.totalMs)} over ${plural(l.visits, "visit")}, ${pct(l.share)} of the total`}
                initial={{ key: "total", dir: "desc" }}
                selected={station}
                onActivate={(l) => setStation(station === l.station ? null : l.station)}
                columns={[
                  { key: "station", label: "Station", sort: (l) => l.station, cell: (l) => STATION_WORDS[l.station], width: "22%" },
                  { key: "total", label: "Total", sort: (l) => l.totalMs, cell: (l) => durationText(l.totalMs), bar: { value: (l) => l.totalMs } },
                  { key: "visits", label: "Visits", num: true, sort: (l) => l.visits, cell: (l) => count(l.visits) },
                  { key: "p50", label: "Median", num: true, sort: (l) => l.p50, cell: (l) => p50Text(groupOf(c1, l.station)) },
                  { key: "mean", label: "Mean", num: true, sort: (l) => (l.visits ? l.totalMs / l.visits : null), cell: (l) => durationText(l.visits ? l.totalMs / l.visits : null) },
                ]}
              />
            </ChartFrame>
          </section>
        </div>
      )}

      <section className="an-section">
        <SectionHead title="Waiting" question="Time a ticket spent not being worked on, by what it waited for." />
        <ChartFrame
          chart="flow-waits"
          title="Waits, by what was waited for"
          summary={(["W1", "W2", "W2b", "W3"] as const).map((id) => `${t[id]?.name}: ${t[id]?.denominator_value ?? 0} measured, median ${p50Text(t[id])}`).join("; ")}
          table={{ columns: [{ label: "Wait" }, { label: "Measured", num: true }, { label: "Median", num: true }, { label: "Mean", num: true }, { label: "90th", num: true }, { label: "Longest", num: true }, { label: "Total", num: true }], rows: (["W1", "W2", "W2b", "W3"] as const).map((id) => [t[id]?.name ?? id, count(t[id]?.denominator_value ?? 0), p50Text(t[id]), durationText(t[id]?.value), durationShows(t[id]?.denominator_value).p90 ? p90Text(t[id]) : "–", durationText(t[id]?.max_ms), durationText(t[id]?.numerator_value)]) }}
          foot={<>Not additive: a hold for execution capacity is part of the queue wait (MACH's work log cannot tell a wait for a free place from a wait for a person), and the approval wait is counted per round. Capacity holds are put together from the scheduler's decisions, when the supervisor runs the work only. <LogNote /></>}
        >
          <RangeRows
            rows={(
              [
                ["W1", "Dependency", "var(--an-bar)"],
                ["W2", "Queue (ready, not dispatched)", "var(--an-bar)"],
                ["W2b", "Execution capacity", "var(--an-live)"],
                ["W3", STATION_WORDS.human, "var(--an-human)"],
              ] as const
            ).map(([id, label, tone]) => {
              const r = t[id];
              const openC = countOr(r?.basis_counts?.open, s.contributors[id], (c) => c.value === null);
              const open = openC.n;
              return { key: id, label, n: r?.denominator_value ?? 0, min: r?.min_ms, p50: r?.p50_ms, p90: r?.p90_ms, max: r?.max_ms, total: r?.numerator_value, tone, open, openAtLeast: openC.atLeast, ...(r?.basis === "not-recorded" ? { note: "not recorded" } : id === "W2b" && r?.value !== null ? { note: `${r?.denominator_value ?? 0} put together from the scheduler` } : {}) };
            })}
          />
        </ChartFrame>
      </section>

      <section className="an-section">
        <SectionHead title="Work in parallel" question="How much ran at once, each on its own scale, against the recorded limit." />
        {s.concurrency ? (() => {
          const limitV = s.concurrency.limits.length ? Math.min(...s.concurrency.limits.map((x) => x.value)) : null;
          const peaks = new Map(s.concurrency.lines.map((l) => [l.kind, l.kind === "execution" ? peakWords(l.counts, l.recorded, limitV) : peakWords(l.counts, undefined, null)] as const));
          const execNote = peaks.get("execution")?.note ?? null;
          return (
          <ChartFrame
            chart="flow-parallel"
            title="Active at once"
            summary={`${s.concurrency.lines.map((l) => `${l.kind === "execution" ? "Executions running" : l.kind === "visit" ? "Tickets at a station" : "Agents working"}: at most ${peaks.get(l.kind)!.shown}${peaks.get(l.kind)!.upTo !== null ? ` (up to ${peaks.get(l.kind)!.upTo})` : ""}`).join("; ")}${execNote ? `. ${execNote}` : ""}`}
            table={{ columns: [{ label: "What ran" }, { label: "At most at once", num: true }, { label: "Recorded limit" }], rows: s.concurrency.lines.map((l) => [l.kind === "execution" ? "Executions running" : l.kind === "visit" ? "Tickets at a station" : "Agents working", `${count(peaks.get(l.kind)!.shown)}${peaks.get(l.kind)!.upTo !== null ? ` (up to ${peaks.get(l.kind)!.upTo})` : ""}`, l.kind === "execution" && s.concurrency!.limits.length ? [...new Set(s.concurrency!.limits.map((x) => x.value))].join(" then ") : "not recorded"]) }}
            foot={`The most active at once in each ${durationText(s.concurrency.bucket_ms)} bucket, counted from recorded spans. The dashed rule is the Factory's recorded limit on executions running at once; it is not inferred from activity, and the number of events is not a workload.${execNote ? ` ${execNote}` : ""}`}
          >
            <StepPanels
              from={s.window.from_ms}
              to={s.window.to_ms}
              bucketMs={s.concurrency.bucket_ms}
              lines={s.concurrency.lines.map((l) => ({ kind: l.kind, label: l.kind === "execution" ? "Executions running" : l.kind === "visit" ? "Tickets at a station" : "Agents working", counts: l.counts, limit: l.kind === "execution" ? s.concurrency!.limits.map((x) => ({ from: x.from_ms, to: x.to_ms, value: x.value })) : [], peak: peaks.get(l.kind)! }))}
            />
          </ChartFrame>
          );
        })() : (
          <NotRecorded title="Concurrency not served" what="This source does not serve counts of work active at once." why="Counts come from the observer's concurrency reply." state="unavailable" />
        )}
      </section>
    </>
  );
}

/**
 * The station visit Analytics was opened from (I-12, journey 3): its measured length and where it sits
 * among this view's measured visits of its station; when the view counts none, why, so the line never
 * reads as a comparison it is not.
 */
function CameFrom({ visit, group, why }: { visit: { station: Station; ms: number | null; ticketId: string; round: number }; group: ReturnType<typeof groupOf>; why: string | null }) {
  const bins = histogramBins(group?.distribution?.histogram);
  const words =
    visit.ms === null
      ? "its length is not measured (it is open, or its end is bounded), so it is not among the measured visits."
      : why || !group
        ? `${durationText(visit.ms)}, measured. This view counts no measured ${STATION_WORDS[visit.station].toLowerCase()} visits to compare it with${why ? `: ${why.replace(/^(not recorded|not available|no value):\s*/i, "")}` : "."}`
        : visitPlaceWords(visitPlace(bins, visit.ms), visit.ms, durationText);
  return (
    <p className="mb-6 max-w-[90ch] rounded-sm border-l-2 border-[var(--an-select)] bg-surface-sunken px-3 py-2 text-body-sm text-ink" data-flow-came-from="">
      <span className="font-semibold">The {STATION_WORDS[visit.station].toLowerCase()} visit you opened this from</span>{" "}
      <span className="font-mono text-[12px] text-ink-muted">
        {visit.ticketId}, round {visit.round}
      </span>
      : {words}
    </p>
  );
}

function StationDetail({ station }: { station: Station }) {
  const { snapshot: s, rows, open } = useAnalytics();
  const g = groupOf(s.grouped[groupedKey("C1", "station")], station);
  const refusals = groupOf(s.grouped[groupedKey("X2", "station")], station);
  const agents = groupOf(s.grouped[groupedKey("K8", "station")], station);
  const tools = groupOf(s.grouped[groupedKey("K10", "station")], station);
  const page = s.contributors[contributorKey("C1", "station", station)];
  // Read from the visit list: a lower bound when the list was cut at its row cap.
  const later = cappedCount(page, (c) => /#([2-9]|\d\d)$/.test(c.ref));
  const revise = s.transitions.filter((x) => x.to === station && transitionKind(x) === "revise").reduce((n, x) => n + x.count, 0);
  const cameFrom = useCameFromVisit();
  const from = cameFrom && cameFrom.station === station ? cameFrom : null;
  if (!g) return <p className="text-body-sm text-ink-muted">No visits to {STATION_WORDS[station].toLowerCase()} in this window.</p>;
  const shows = durationShows(g.denominator);
  const bins = histogramBins(g.distribution?.histogram);
  return (
    <div className="flex flex-col gap-4">
      <dl className="grid grid-cols-2 gap-4 @[520px]:grid-cols-4" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(110px, 1fr))" }}>
        {(
          [
            ["Measured visits", count(g.denominator)],
            [shows.single ? "The one visit" : "Median", shows.single ? durationText(g.value) : p50Text(g)],
            ["Mean", shows.mean ? durationText(g.value) : "–"],
            ["90th percentile", shows.p90 ? p90Text(g) : "too few"],
            ["Longest", durationText(g.max_ms)],
            ["Revise entries", count(revise)],
            ["Visits after the first", cappedText(later, count)],
            ["Open, unknown", `${count(g.basis_counts?.open ?? 0)}, ${count(g.basis_counts?.unknown ?? 0)}`],
            ["Gate refusals", refusals ? `${count(refusals.numerator)} of ${count(refusals.denominator)}` : "none"],
          ] as const
        ).map(([k, v]) => (
          <div key={k}>
            <dt className="text-caption text-ink-muted">{k}</dt>
            <dd className="an-fig text-[17px] text-ink">{v}</dd>
          </div>
        ))}
      </dl>
      <p className="-mt-2 text-caption text-ink-subtle" data-figure-limits="">
        Measured visits only, from each ticket's station history: an open or unknown visit is counted apart, never averaged; revise entries are recorded moves back to this station, visits after the first are read from the visit list.
      </p>
      {station === "groom" ? <GroomBySize /> : null}
      <ChartFrame
        chart="flow-visit-durations"
        title="Visit durations"
        question="Every measured visit, in buckets of a doubling of time."
        summary={`${plural(g.denominator ?? 0, "measured visit")} to ${STATION_WORDS[station]}; median ${p50Text(g)}${shows.p90 ? `, 90th percentile ${p90Text(g)}` : ""}, longest ${durationText(g.max_ms)}.`}
        table={{ columns: [{ label: "From" }, { label: "To" }, { label: "Visits", num: true }], rows: bins.map((b) => [durationText(b.fromMs), durationText(b.toMs), count(b.count)]) }}
        foot={<>Percentiles marked “about” are read inside the observer's buckets; the others are exact, over every measured visit. <LogNote /></>}
      >
        <DurationHistogram buckets={g.distribution?.histogram} p50={shows.median ? g.p50_ms : undefined} p90={shows.p90 ? g.p90_ms : undefined} mark={from && from.ms !== null ? { ms: from.ms, label: `this visit ${durationText(from.ms)}` } : undefined} name="visits" />
      </ChartFrame>
      <div>
        <div className="mb-1 flex items-baseline justify-between">
          <h3 className="text-label text-ink">Slowest visits</h3>
          {rows ? (
            <button type="button" className="an-link text-body-sm" onClick={() => rows({ key: contributorKey("C1", "station", station), title: `${STATION_WORDS[station]} visits, slowest first`, unit: "ms" })}>
              All {count(page?.total ?? 0)} visits
            </button>
          ) : null}
        </div>
        <RefList items={(page?.items ?? []).filter((c) => c.value !== null).slice(0, 5)} unit="ms" onOpen={open} />
      </div>
      {agents ? (
        <p className="text-body-sm text-ink-muted">
          Agents labelled for {STATION_WORDS[station]}:<span className="an-num font-semibold text-ink">{count(agents.denominator)}</span>, median <span className="an-num font-semibold text-ink">{p50Text(agents)}</span>
          {tools?.value !== null && tools?.value !== undefined ? (
            <>
              , <span className="an-num font-semibold text-ink">{tools.value.toFixed(1)}</span> tool calls each on average (a count only)
            </>
          ) : null}
          . Station read from the agent's label{agents.coverage.share !== null && agents.coverage.share < 1 ? `; coverage ${coverageText(agents.coverage)}` : ""}.
        </p>
      ) : null}
    </div>
  );
}

/**
 * M18: time at Groom for small changes beside full slices. A small change that became a full slice is
 * counted as a full slice, with a note of how many did. Too few visits on either side: the counts in
 * words, no figure set beside another.
 */
function GroomBySize() {
  const { snapshot: s } = useAnalytics();
  const split = groomSplit(s.grouped[groupedPairKey("C1", "station", "change")], s.grouped[groupedPairKey("C2", "station", "widened")]);
  const note = split.state === "not-told-apart" ? null : widenedWords(split.widened);
  return (
    <div data-groom-by-size={split.state}>
      <h3 className="mb-1 text-label text-ink">Small changes beside full slices</h3>
      {split.state === "not-told-apart" ? (
        <p className="text-body-sm text-ink-muted">Small changes are not told apart from full slices here. {split.reason}</p>
      ) : split.state === "too-few" ? (
        <p className="text-body-sm text-ink-muted">{tooFewWords(split)}</p>
      ) : (
        <table className="an-table">
          <caption className="sr-only">Measured groom visits of small changes and of full slices</caption>
          <thead>
            <tr>
              <th scope="col">Ticket</th>
              <th scope="col" className="num">Measured visits</th>
              <th scope="col" className="num">Median</th>
              <th scope="col" className="num">Mean</th>
            </tr>
          </thead>
          <tbody>
            {([["Small change", split.small], ["Full slice", split.full]] as const).map(([label, g]) => (
              <tr key={label}>
                <th scope="row">{label}</th>
                <td className="num an-num">{count(g.denominator)}</td>
                <td className="num an-num font-semibold">{p50Text(g)}</td>
                <td className="num an-num">{durationText(g.value)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {note ? <p className="mt-1 text-caption text-ink-subtle">{note}</p> : null}
    </div>
  );
}

function HumanDetail() {
  const { snapshot: s } = useAnalytics();
  const w3 = s.totals.W3;
  const byRisk = s.grouped[groupedKey("W3", "risk")];
  const shows = durationShows(w3?.denominator_value);
  const bins = histogramBins(w3?.distribution?.histogram);
  return (
    <div className="flex flex-col gap-4">
      <p className="text-body-sm text-ink-muted">A wait for a person's approval after review, not a station visit. It is required by the risk tier; nothing here suggests skipping it.</p>
      <Readout row={w3} label="Approval wait" drill={{ key: "W3", title: "Waits for a person's approval", unit: "ms" }} />
      <ChartFrame chart="flow-approval-durations" title="Approval waits" summary={`${w3?.denominator_value ?? 0} measured approval waits.`} table={{ columns: [{ label: "From" }, { label: "To" }, { label: "Waits", num: true }], rows: bins.map((b) => [durationText(b.fromMs), durationText(b.toMs), count(b.count)]) }} foot={<LogNote />}>
        <DurationHistogram buckets={w3?.distribution?.histogram} p50={shows.median ? w3?.p50_ms : undefined} p90={shows.p90 ? w3?.p90_ms : undefined} name="waits" tone="var(--an-human)" />
      </ChartFrame>
      <p className="text-caption text-ink-subtle">
        By risk: {(byRisk?.groups ?? []).map((g) => `${g.key} ${plural(g.denominator ?? 0, "measured wait")}, median ${p50Text(g)}`).join("; ") || "none"}. Measured waits only: a wait still open is not counted.
      </p>
    </div>
  );
}
