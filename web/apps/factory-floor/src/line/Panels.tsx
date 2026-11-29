/**
 * The Line's side panel: what just happened (nothing selected), one ticket (why it is here, what it
 * needs from a person, where the time went, facts, the command to copy), or one station (who works
 * there, how long it takes, how often it sends work back, where its model is set).
 */
import { ArrowLeft } from "lucide-react";
import type { ReactNode } from "react";
import { CommandLine } from "@mach/ui";
import type { EntityRef, Moment } from "../sim";
import { useSceneStore } from "../scene";
import { FreeText, KindWords } from "../shell/inspector/FreeText";
import { momentText, quotingKindOf } from "../shell/history";
import { usePeopleVersion } from "../live/people";
import { duration, getTimeBase, timecode, wallMoment } from "../shell/time";
import { When } from "../shell/When";
import { LINE_STATIONS, sentBackWords, smallChangeWords, timesWords, type LineRow, type StationStat, type StationTime } from "./model";
import { StatePill } from "./Marks";
import { costWords, feedParts, modelWords } from "./words";
import { EpicName, issueWords } from "./Epic";
import { CommandsPart, LanesPart } from "./Lanes";
import type { CommandsPanel, LanesPanel } from "./lanesModel";

export function Back({ onBack }: { onBack: () => void }) {
  return (
    <button type="button" onClick={onBack} className="inline-flex items-center gap-1 text-body-sm font-semibold text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2">
      <ArrowLeft aria-hidden="true" className="size-3.5" />
      Back to what just happened
    </button>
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

const BASIS_WORDS: Readonly<Record<StationTime["basis"], string>> = { measured: "", "so-far": " so far", "at-most": " at most" };

/** Where the time went: one bar per station visit, rework marked in words as well as colour. */
function TimeBars({ times }: { times: readonly StationTime[] }) {
  if (!times.length) return <p className="text-body-sm text-ink-muted">No station visit is recorded yet.</p>;
  const max = Math.max(1, ...times.map((t) => t.ms ?? 0));
  return (
    <ul className="grid grid-cols-[76px_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1 text-body-sm" data-time-bars="">
      {times.map((t, i) => (
        <li key={i} className="contents">
          <span className="truncate text-ink">{t.person ? (t.who ?? "Person's approval") : LINE_STATIONS[t.column]!.name}</span>
          <span className="h-2 min-w-0">
            <span
              className={t.basis === "so-far" ? "block h-full rounded-xs bg-factory-live" : t.rework ? "block h-full rounded-xs bg-factory-fail" : "block h-full rounded-xs bg-factory-route"}
              style={{ width: `${t.ms === null ? 0 : Math.max(4, (t.ms / max) * 100)}%` }}
            />
          </span>
          <span className="whitespace-nowrap text-right text-caption text-ink-muted tabular">
            {/* A visit with no recorded length shows its bar empty and no words beside it. */}
            {t.ms === null ? null : `${duration(t.ms)}${BASIS_WORDS[t.basis]}${t.rework ? ", again" : ""}`}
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
  whySaidBelow = false,
}: {
  /** The decision part below opens with the same sentence as "Why it is here": said once, there. */
  whySaidBelow?: boolean;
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
      <p className="mt-4 font-mono text-[13px] text-ink-muted">{row.ticketId}</p>
      <h3 tabIndex={-1} data-inspector-heading="" className="font-sans text-title-3 font-bold leading-snug text-ink outline-none">
        {row.title ? <FreeText field="sliceTitle" text={row.title} /> : "Title not recorded"}
      </h3>
      <p className="mt-2 flex flex-wrap items-center gap-2">
        <StatePill state={row.state} label={row.state === "working" ? row.activity : undefined} />
        {/* "Building" already says where it is; another state says the station. */}
        {/* A stopped ticket's panel says where it stopped, once. */}
        {(row.state === "working" && row.activity && !row.beforeMerge) || stopped ? null : <span className="text-body-sm text-ink-muted">{row.beforeMerge ? `at ${station}, before Merge` : `at ${station}`}</span>}
      </p>
      {stopped ? (
        <div className="mt-5">{stopped}</div>
      ) : (
      <>
      <Part title="Why it is here">
        {whySaidBelow && decide ? null : <p className="text-body-sm text-ink">{row.why}</p>}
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
        {row.since !== null && row.state !== "working" ? <p className="mt-1 text-caption text-ink-muted">Since <When t={row.since} inline age={false} />, {duration(Math.max(0, now - row.since))} ago.</p> : null}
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
            ...(row.changeRecord ? ([["Change record", <span key="c" className="break-all font-mono text-[13px]">{row.changeRecord}</span>]] as const) : []),
            ...(row.cost ? ([["Cost", costWords(row.cost)]] as const) : []),
          ]}
        />
      </Part>
      <p className="mt-5 flex flex-wrap items-center gap-x-3 gap-y-2">
        <button type="button" onClick={onRecord} data-open-record="" className="rounded-sm border border-line-control bg-surface px-3 py-1.5 text-body-sm font-semibold text-ink hover:bg-surface-sunken">
          Open the full record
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
          The setting: <code className="font-mono">{station.tiers}</code> in <code className="font-mono">.factory/config.json</code>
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
  usePeopleVersion();
  return (
    <div data-line-panel="feed">
      <h3 tabIndex={-1} data-inspector-heading="" className="font-sans text-title-3 font-bold leading-snug text-ink outline-none">
        What just happened
      </h3>
      <p className="mt-0.5 text-body-sm text-ink-muted">Newest first. Pick a ticket or a station to look closer.</p>
      {moments.length === 0 ? (
        <p className="mt-4 text-body-sm text-ink-muted" data-feed-empty="">
          {held ? "No significant moment is in the history this page holds. Each step the Factory records from now on appears here." : "Nothing has happened yet. Each step the Factory records appears here as it happens."}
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
    </div>
  );
}

