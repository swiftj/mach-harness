/**
 * The Line's side panel: what just happened (nothing selected), with the recent tooling changes landed without a
 * ticket under it, one ticket (why it is here, what it
 * needs from a person, where the time went, facts, the command to copy), or one station (who works
 * there, how long it takes, how often it sends work back, where its model is set).
 */
import { ArrowLeft } from "lucide-react";
import type { ReactNode } from "react";
import { CommandLine, CopyPath } from "@mach/ui";
import type { EntityRef, Moment } from "../sim";
import { useSceneStore } from "../scene";
import { FreeText, KindWords } from "../shell/inspector/FreeText";
import { momentText, quotingKindOf } from "../shell/history";
import { usePeopleVersion, useRiskWhy } from "../live/people";
import { useSource } from "../shell/source/context";
import { unchecked } from "../text/unchecked";
import { UncheckedText } from "../text/UncheckedText";
import { duration, getTimeBase, timecode, wallMoment } from "../shell/time";
import { ageWords } from "@mach/ui/datetime";
import { When } from "../shell/When";
import { LINE_STATIONS, sentBackWords, smallChangeWords, timesWords, type HighRiskWhy, type LineRow, type StationStat, type StationTime } from "./model";
import { StatePill } from "./Marks";
import { costWords, feedParts, modelWords } from "./words";
import { EpicName, issueWords } from "./Epic";
import { CommandsPart, LanesPart } from "./Lanes";
import { ParkedPart } from "../parked/ParkedPart";
import { LandedPart } from "../needs/LandedPart";
import { ToolingChanges } from "../tooling/ToolingChanges";
import type { CommandsPanel, LanesPanel } from "./lanesModel";

export function Back({ onBack }: { onBack: () => void }) {
  return (
    <button type="button" onClick={onBack} className="inline-flex items-center gap-1 text-body-sm font-semibold text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2">
      <ArrowLeft aria-hidden="true" className="size-3.5" />
      Back to what just happened
    </button>
  );
}

/** Characters of the rule's reason and of a person's words shown before "Show all" (the observer keeps 600 and 2,000). */
const RISK_REASON_MAX = 600;
const RISK_WORDS_MAX = 600;

/**
 * 0.38.1: what High risk means for this ticket, said first and in full; then, from 0.50.0, why it is High: the rule's
 * reason in its own words, and the person who set the tier with their words as a quotation (STYLE_GUIDE principle 4).
 * Why is asked of the observer while the panel shows it; a ticket with no reason recorded reads exactly as before.
 */
function HighRiskNote({ ticketId, note, why }: { ticketId: string; note: string; why: HighRiskWhy | null }) {
  const { client } = useSource();
  useRiskWhy(client, ticketId, "panel");
  const reason = why?.reason ? unchecked(why.reason, "risk reason", RISK_REASON_MAX) : null;
  const words = why?.person?.words ? unchecked(why.person.words, "risk why", 2000) : null;
  return (
    <div data-high-risk-note="" className="mt-3 rounded-sm border border-factory-human px-3 py-2 text-body-sm text-ink">
      <p>{note}</p>
      {reason ? (
        <p className="mt-1" data-high-risk-why="">
          Why it is High: <UncheckedText text={reason} max={RISK_REASON_MAX} />
          {why?.file ? <span className="text-ink-muted"> ({why.file})</span> : null}
        </p>
      ) : null}
      {why?.person ? (
        <>
          <p className="mt-1" data-high-risk-person="">
            {why.person.lead}
          </p>
          {words ? (
            <blockquote className="mt-1 border-l-2 border-line-strong pl-2 italic" data-high-risk-words="">
              <UncheckedText text={words} max={RISK_WORDS_MAX} />
            </blockquote>
          ) : null}
        </>
      ) : null}
    </div>
  );
}

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mt-5">
      <h4 className="mb-1.5 text-label text-ink-muted">{title}</h4>
      {children}
    </section>
  );
}

function Facts({ rows }: { rows: ReadonlyArray<readonly [string, ReactNode]> }) {
  return (
    <dl className="grid grid-cols-[120px_minmax(0,1fr)] gap-x-3 gap-y-1 text-body-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-ink-muted">{k}</dt>
          <dd className="text-ink">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

const BASIS_WORDS: Readonly<Record<StationTime["basis"], string>> = { measured: "", "so-far": " so far", "last-record": " to the last record", "at-most": " at most" };

const ordinal = (n: number): string => `${n}${n % 100 >= 11 && n % 100 <= 13 ? "th" : ((["th", "st", "nd", "rd"] as const)[n % 10] ?? "th")}`;

/** Who answered at the approval gate, by the name MACH recorded; null when none is ("a person" adds nothing to "Person's approval"). */
function whoOf(t: StationTime): string | null {
  const m = /^Person's approval, (.+)$/.exec(t.who ?? "");
  const name = m?.[1]?.trim() ?? null;
  return name && name.toLowerCase() !== "a person" ? name : null;
}

/** Where the time went: one bar per station, its latest visit; a station the work went back to says which visit this is. */
function TimeBars({ times }: { times: readonly StationTime[] }) {
  if (!times.length) return <p className="text-body-sm text-ink-muted">No station visit is recorded yet.</p>;
  const max = Math.max(1, ...times.map((t) => t.ms ?? 0));
  return (
    <ul className="grid grid-cols-[minmax(76px,max-content)_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1 text-body-sm" data-time-bars="">
      {times.map((t, i) => (
        <li key={i} className="contents">
          {/* The station's name whole (never cut); a person's wait names who answered, on a second line, when a name is recorded. */}
          <span className="text-ink">
            {t.person ? (
              <>
                Person's approval
                {whoOf(t) ? <span className="block text-caption text-ink-muted">{whoOf(t)}</span> : null}
              </>
            ) : (
              LINE_STATIONS[t.column]!.name
            )}
          </span>
          <span className="h-2 min-w-0">
            <span
              className={t.basis === "so-far" ? "block h-full rounded-xs bg-factory-live" : t.rework ? "block h-full rounded-xs bg-factory-fail" : "block h-full rounded-xs bg-factory-route"}
              style={{ width: `${t.ms === null ? 0 : Math.max(4, (t.ms / max) * 100)}%` }}
            />
          </span>
          <span className="whitespace-nowrap text-right text-caption text-ink-muted tabular">
            {/* A visit with no recorded length shows its bar empty and no words beside it. */}
            {t.ms === null ? null : `${duration(t.ms)}${BASIS_WORDS[t.basis]}${t.visits > 1 ? `, ${ordinal(t.visits)} time` : ""}`}
          </span>
        </li>
      ))}
    </ul>
  );
}

export function TicketPanel({
  row,
  now,
  lanes,
  commands,
  onBack,
  onRecord,
  onFloor,
  decide,
  stopped,
  why,
}: {
  /** "Why it is here" when MACH's own list gives the reason (src/needs); else the row's own reading. Said once, here. */
  why?: ReactNode;
  row: LineRow;
  now: number;
  lanes?: LanesPanel | null;
  commands?: CommandsPanel | null;
  onBack: () => void;
  onRecord: () => void;
  onFloor: () => void;
  /** M23: where the person can decide here, the decision part (src/needs/Decide.tsx) in place of the command to copy. */
  decide?: ReactNode;
  /** A ticket stopped for a person: what stopped it and its decision (src/stopped), in place of "Why it is here" and the decision. */
  stopped?: ReactNode;
}) {
  const station = LINE_STATIONS[row.column]!.name;
  return (
    <div data-line-panel="ticket" data-ticket={row.ticketId}>
      <Back onBack={onBack} />
      {/* The title a person wrote, under the ticket's ID; with none recorded the ID is the heading. */}
      {row.title ? <p className="mt-4 font-mono text-[13px] text-ink-muted">{row.ticketId}</p> : null}
      <h3 tabIndex={-1} data-inspector-heading="" className={`${row.title ? "" : "mt-4 "}font-sans text-title-3 font-bold leading-snug text-ink outline-none`}>
        {row.title ? <FreeText field="sliceTitle" text={row.title} /> : `Ticket ${row.ticketId}`}
      </h3>
      <p className="mt-2 flex flex-wrap items-center gap-2">
        {/* The row's own word ("Building at the last record", "Sent back to Build"): the header and the row say one state. */}
        <StatePill state={row.state} label={row.state === "working" ? row.activity : row.state === "held" && row.word ? row.word : undefined} />
        {/* "Building" already says where it is; another state says the station. */}
        {/* A stopped ticket's panel says where it stopped, once. */}
        {(row.state === "working" && row.activity && !row.beforeMerge) || stopped ? null : <span className="text-body-sm text-ink-muted">{row.beforeMerge ? `at ${station}, before Merge` : `at ${station}`}</span>}
      </p>
      {/* 0.38.1: what High risk means for this ticket, said first and in full. */}
      {row.riskNote ? <HighRiskNote ticketId={row.ticketId} note={row.riskNote} why={row.riskWhy ?? null} /> : null}
      {stopped ? (
        <div className="mt-5">{stopped}</div>
      ) : (
      <>
      {/* A ticket that waits says what it waits on; one being worked on says why it is at this station. */}
      <Part title={row.state === "working" || row.state === "landed" || row.state === "closed" || row.state === "parked" ? "Why it is here" : "What it is waiting on"}>
        {/* A person parked it: who, when and their words first, as a quotation; then what parking means. */}
        {row.parking ? <div className="mb-2"><ParkedPart ticketId={row.ticketId} parking={row.parking} /></div> : null}
        <p className="text-body-sm text-ink" data-line-why="">{why ?? row.why}</p>
        {row.held?.kind === "supervisor" ? (
          <p className="mt-1 text-body-sm text-ink">
            <FreeText field="heldWhy" text={row.held.freeText} />
          </p>
        ) : null}
        {row.personWords ? (
          <p className="mt-1 text-body-sm text-ink">
            <FreeText field="personNeeded" text={row.personWords} />
          </p>
        ) : null}
        {/* When it came to be here, with its age beside it, as every moment in a pane says it. */}
        {row.since !== null && row.state !== "working" && row.state !== "parked" ? (
          <p className="mt-1 text-caption text-ink-muted">
            Since <When t={row.since} inline />
            {getTimeBase() === "wall" ? null : `, ${ageWords(now - row.since)}`}.
          </p>
        ) : null}
      </Part>
      {decide ? (
        <div className="mt-5">{decide}</div>
      ) : (
      <Part title="What it needs from you">
        <p className="text-body-sm text-ink">{row.needs}</p>
        <CommandLine className="mt-2" command={row.command} purpose={`for ${row.ticketId}`} />
        {row.alsoCommand ? (
          <CommandLine className="mt-1.5" command={row.alsoCommand} purpose={`also for ${row.ticketId}`} />
        ) : row.state === "stopped" ? (
          <CommandLine className="mt-1.5" command={`/mach explain ${row.ticketId}`} purpose={`to explain ${row.ticketId}`} />
        ) : null}
        {row.stop === "policy-owner" ? <p className="mt-1.5 text-caption text-ink-muted">Fill in the policy's ID and the owner's own words; only the owner accepts a concern.</p> : null}
      </Part>
      )}
      </>
      )}
      {/* 0.51.0: a merged or closed ticket MACH can still send back with a person's review. Quiet: nothing waits on it. */}
      {row.parking ? null : <LandedPart ticketId={row.ticketId} frame={(title, children) => <Part title={title}>{children}</Part>} />}
      <Part title="Where the time went">
        <TimeBars times={row.times} />
      </Part>
      {lanes ? (
        <Part title="Lanes">
          <LanesPart panel={lanes} />
        </Part>
      ) : null}
      {commands ? (
        <Part title="Its commands">
          <CommandsPart panel={commands} />
        </Part>
      ) : null}
      <Part title="Facts">
        <Facts
          rows={[
            // A fact no record gives (no issue tracker linked, no epic, no risk, no cost) is left out, not said to be missing.
            ...(issueWords(row.issue) ? ([["Issue", issueWords(row.issue)]] as const) : []),
            ...(row.epicTitle?.trim() || row.epicId
              ? ([
                  [
                    "Epic",
                    <span key="e">
                      {/* The name a person wrote, then its ID; the panel says once, under the facts, that names are not checked. */}
                      <EpicName row={row} />
                      {row.epicTitle && row.epicId ? <span className="font-mono text-caption text-ink-muted">{` · ${row.epicId}`}</span> : null}
                    </span>,
                  ],
                ] as const)
              : []),
            ...(row.smallChange ? ([["Small change", row.smallChange.widened ? smallChangeWords(row.smallChange) : "yes"]] as const) : []),
            // A Jira key and a change record only where there is one: a ticket at work has no change record yet, and a project without Jira has no key.
            ...(row.jira ? ([["Jira", <span key="j" className="font-mono text-[13px]">{row.jira}</span>]] as const) : []),
            ...(row.risk ? ([["Risk", row.risk]] as const) : []),
            // The round in force, counted from the last carry-on; a stopped ticket's rounds are listed above.
            ...(row.state === "stopped" ? [] : ([["Round", String(row.round ?? 1)]] as const)),
            ...(row.rechecks ? ([["Rechecked", `the merge-time check sent it back ${timesWords(row.rechecks)}; no judging round used`]] as const) : []),
            // Written, said in words; its path only behind "Copy path", for a person who wants to open it.
            ...(row.changeRecord
              ? ([
                  [
                    "Change record",
                    <span key="c" className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
                      Written
                      <CopyPath path={row.changeRecord} what="the change record" />
                    </span>,
                  ],
                ] as const)
              : []),
            ...(row.cost ? ([["Cost", costWords(row.cost)]] as const) : []),
          ]}
        />
      </Part>
      <p className="mt-5 flex flex-wrap items-center gap-x-3 gap-y-2">
        <button type="button" onClick={onRecord} data-open-record="" className="rounded-sm border border-line-control bg-surface px-3 py-1.5 text-body-sm font-semibold text-ink hover:bg-surface-sunken">
          Open progress tracker
        </button>
        <span className="text-caption text-ink-muted">or double-click the ticket (Enter on it)</span>
      </p>
      <p className="mt-3">
        <button type="button" onClick={onFloor} className="text-body-sm font-semibold text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2">
          Show it on the Floor
        </button>
      </p>
    </div>
  );
}

export function StationPanel({ column, stat, onBack }: { column: number; stat: StationStat | undefined; onBack: () => void }) {
  const station = LINE_STATIONS[column]!;
  const models = stat ? modelWords(stat.models) : null;
  const back = stat ? sentBackWords(stat.sentBack) : null;
  return (
    <div data-line-panel="station" data-station={station.key}>
      <Back onBack={onBack} />
      <h3 tabIndex={-1} data-inspector-heading="" className="mt-4 font-sans text-title-3 font-bold leading-snug text-ink outline-none">
        {station.name}
      </h3>
      <p className="mt-1 text-body-sm text-ink-muted">{station.does}</p>
      <Part title="Who works here">
        <Facts
          rows={[
            ["Worker", station.worker],
            ...(models ? ([["Models seen", models]] as const) : []),
            ["At work now", `${stat?.atWork ?? 0} ticket${stat?.atWork === 1 ? "" : "s"}`],
          ]}
        />
      </Part>
      {stat?.typicalMs != null || stat?.sentBack ? (
        <Part title="In the history held">
          <Facts
            rows={[
              ...(stat?.typicalMs != null ? ([["Typical time", `${duration(stat.typicalMs)}, the middle of ${stat.sample} finished visit${stat.sample === 1 ? "" : "s"}`]] as const) : []),
              ...(stat?.sentBack ? ([["Sent back", back ?? "nothing decided here yet"]] as const) : []),
            ]}
          />
        </Part>
      ) : null}
      <Part title="To change the model for this station">
        <p className="text-body-sm text-ink-muted">Its model is one of the project's Factory settings, chosen by tier.</p>
        {/* The setting's name, once and quietly: a person needs it to change it. */}
        <p className="mt-1 text-caption text-ink-subtle">
          The setting: <code className="font-mono">{station.tiers}</code>, in the project's Factory settings.
        </p>
      </Part>
    </div>
  );
}

/** What just happened: the newest significant moments, newest first, in the history's own sentences. */
/**
 * The feed's time column: real history gives the day on one line ("Today", "Yesterday", "24 Nov") and
 * the clock under it, with its age under that when it is older; the full moment and zone in its title.
 * The Simulation gives its time code.
 */
function FeedTime({ t }: { t: number }) {
  if (getTimeBase() !== "wall") return <time className="pt-px font-mono text-[12px] text-ink-subtle tabular">{timecode(t)}</time>;
  const w = wallMoment(t);
  const day = w.day === "today" ? "Today" : w.day === "yesterday" ? "Yesterday" : w.text.slice(0, w.text.length - w.clock.length).replace(/,?\s*$/, "");
  return (
    <time dateTime={w.iso} title={w.exact} aria-label={w.age ? `${w.exact}, ${w.age}` : w.exact} className="flex flex-col whitespace-nowrap pt-px font-mono text-[12px] leading-tight text-ink-subtle tabular" data-moment={w.day}>
      <span>{day}</span>
      <span>{w.clock}</span>
      {w.age ? <span className="text-[11px]">{w.age}</span> : null}
    </time>
  );
}

export function Feed({ moments, onTicket }: { moments: readonly Moment[]; onTicket: (ref: EntityRef) => void }) {
  const log = useSceneStore((s) => s.log);
  const source = useSceneStore((s) => s.source);
  const held = useSceneStore((s) => s.source !== "simulation" && s.log.size() > 0);
  const connecting = useSceneStore((s) => s.source !== "simulation" && s.connection?.state === "connecting");
  usePeopleVersion();
  return (
    <div data-line-panel="feed">
      <h3 tabIndex={-1} data-inspector-heading="" className="font-sans text-title-3 font-bold leading-snug text-ink outline-none">
        What just happened
      </h3>
      <p className="mt-0.5 text-body-sm text-ink-muted">Newest first. Pick a ticket or a station to look closer.</p>
      {moments.length === 0 ? (
        <p className="mt-4 text-body-sm text-ink-muted" data-feed-empty="">
          {connecting ? "The history is loading; what happened appears here once it is read." : held ? "No significant moment is in the history this page holds. Each step the Factory records from now on appears here." : "Nothing has happened yet. Each step the Factory records appears here as it happens."}
        </p>
      ) : (
        <ul className="mt-3 divide-y divide-line border-y border-line" data-feed="">
          {moments.map((m) => {
            const kind = source === "simulation" ? null : quotingKindOf(log, m);
            // The ticket is named once: the link stands where the sentence names it.
            const text = source === "simulation" ? m.text : momentText(log, m);
            const parts = m.ticketId ? feedParts(text, m.ticketId) : null;
            return (
              <li key={m.id} className="grid grid-cols-[minmax(76px,max-content)_minmax(0,1fr)] gap-2 py-2 text-body-sm">
                <FeedTime t={m.t} />
                <span className="min-w-0 text-ink" data-feed-sentence="">
                  {parts?.before ? <KindWords kind={kind} text={parts.before} /> : null}
                  {m.ticketId ? (
                    <button type="button" onClick={() => onTicket(`cell:${m.ticketId}`)} className="font-mono text-[12.5px] font-semibold text-accent-ink underline decoration-1 underline-offset-[3px]">
                      {m.ticketId}
                    </button>
                  ) : null}
                  <KindWords kind={kind} text={parts ? parts.after : text} />
                </span>
              </li>
            );
          })}
        </ul>
      )}
      <ToolingChanges />
    </div>
  );
}

