/**
 * The record behind a selected entity, for every kind (contract sections 7 and 8): who stands behind
 * it (authoritative, observed, reconstructed; the simulation's are simulated), the id of the event
 * that last set it, the fields that apply but are not recorded ("Not recorded", never 0 or blank),
 * and the fields the observer filled by inference ("read from its label").
 *
 * Its start and end times are not repeated here: the header and the anatomy show them, and the
 * evidence shows each record's time. A time a record carried needs no note; only a start or end that
 * was not recorded, or that the observer placed or bounded, is said ("Times").
 *
 * The simulation keeps the M6.0 telemetry class of its events (exists, derivable, missing): it says
 * what MACH would know today, which is a different question from where a real value came from.
 */
import { EVENT_CATALOG, fieldWords, findAgent, plainWords, refKind, sourceRuntimeOf, streamObservationOf, type AnyRef, type AnySimEvent, type EntityMeta, type Scene } from "../../sim";
import { useScene, useSceneStore } from "../../scene";
import { AUTHORITY_WORDS, AuthorityBadge, Facts, Section, TelemetryBadge, useEntityEvents } from "./parts";
import { recordTimesWords, runtimeStateWords } from "./words";

export const RULE_WORDS: Readonly<Record<string, string>> = {
  label: "read from its label",
  "time-window": "placed by its time window",
  execution: "taken from its execution",
  "unclosed-visit": "bounded by the next entry: it never recorded an exit",
  "execution-ended": "bounded by its execution's end: it never recorded an exit",
  "process-ended": "taken from when its run's process ended",
  station: "taken from its station",
  "awaiting-human": "taken from its station: it waits for a person",
  "no-agent-type": "no agent type was recorded, so it is shown as a general worker",
  "unrecognised-agent-type": "its agent type is not one MACH names, so it is shown as a general worker",
  "closed-by-cleanup": "placed at the clean-up: it never recorded an exit",
};

/**
 * The fields a pane says itself, so the sentence below does not say them twice. A fact no record gives
 * is left out of a pane's facts (never a bare "Not recorded" row) and said once, here. The header's
 * start ("openedAt", "since") is said by "Times".
 */
const SAID_IN_PANE: Readonly<Record<string, readonly string[]>> = {
  cell: ["openedAt"],
  slice: ["since"],
};

/** A field name in words, from the one table (sim/human.ts). */
export const fieldWord = (field: string): string => {
  // An id the observer read from a label ("ids.station"): what it says, never the record's field path.
  const id = /^ids\.([a-z_]+)$/.exec(field)?.[1];
  if (id) return `Which ${plainWords(id.replace(/_id$/, "")).toLowerCase()} it belongs to`;
  return fieldWords(field);
};

/** The entity's meta, if it has one (a station visit: its latest visit's). */
function metaOf(entity: AnyRef, value: unknown): EntityMeta | null {
  if (!value || typeof value !== "object") return null;
  if (entity.startsWith("station:")) {
    const station = entity.slice(entity.lastIndexOf("/") + 1);
    const visits = (value as { visits?: ReadonlyArray<{ station: string; meta: EntityMeta }> }).visits;
    const last = visits ? [...visits].reverse().find((v) => v.station === station) : undefined;
    return last?.meta ?? null;
  }
  return (value as { meta?: EntityMeta }).meta ?? null;
}

/**
 * The execution whose stream an entity was read from (an execution, its workflow, an agent, a tool
 * call), or null: other kinds are not stream records.
 */
function streamExecutionOf(scene: Scene, entity: AnyRef, value: unknown): string | null {
  const v = (value ?? {}) as { id?: string; executionId?: string | null; agentId?: string };
  switch (refKind(entity)) {
    case "execution":
      return v.id ?? null;
    case "workflow":
    case "agent":
      return v.executionId ?? null;
    case "tool":
      return v.agentId ? (findAgent(scene, v.agentId)?.executionId ?? null) : null;
    default:
      return null;
  }
}

/**
 * Which of an entity's times the pane already shows (its header's "since"): a "Times" line never says
 * a time is not recorded when the pane shows that time.
 */
export interface ShownTimes {
  readonly start: boolean;
  readonly end: boolean;
}

/** "No record gives its title or summary, and this pane does not guess them." */
export function missingSentence(fields: readonly string[]): string {
  const words = fields.map((f) => f.toLowerCase());
  const list = words.length > 1 ? `${words.slice(0, -1).join(", ")} or ${words[words.length - 1]}` : (words[0] ?? "");
  return `No record gives its ${list}, and this pane does not guess ${words.length > 1 ? "them" : "it"}.`;
}

export function Provenance({ entity, value, shown = { start: false, end: false } }: { entity: AnyRef; value: unknown; shown?: ShownTimes }) {
  const source = useSceneStore((s) => s.source);
  const { all, happened } = useEntityEvents(entity);
  const latest = all[happened - 1] ?? null;
  const meta = metaOf(entity, value);
  // Stream records (observer M6.2): the Claude Code runtime that wrote them, as the observer judged
  // its records (proven, compatible but unproven, some refused, not stated yet). Said, never silent.
  const factory = useSceneStore((s) => s.factoryStatus);
  const runtime = useScene((s) => {
    if (source === "simulation") return null;
    const x = streamExecutionOf(s, entity, value);
    if (!x || !s.executions[x] || s.executions[x].meta.authority === "simulated") return null;
    return runtimeStateWords(streamObservationOf(s, x, sourceRuntimeOf(factory?.sources, x)));
  });

  if (source === "simulation") {
    const kind = latest ? (latest.event as AnySimEvent).type : null;
    return (
      <Section title="How this is known" id={`rec-${entity}`}>
        <Facts
          facts={[
            ["Source", <AuthorityBadge key="a" authority="simulated" />],
            kind ? ["Would MACH know it today", <TelemetryBadge key="t" telemetry={EVENT_CATALOG[kind]?.telemetry ?? "missing"} />] : null,
          ]}
        />
      </Section>
    );
  }

  // The fields the pane's own facts already call not recorded are not listed again here.
  const said = SAID_IN_PANE[refKind(entity)] ?? [];
  // A start the pane shows (placed by the observer, and said so under "Times") is not also "not recorded".
  // A visit that ended without an exit record: its pane's status and "Why" say so, and that its outcome
  // is not known, once. The end the observer placed and the missing outcome are not said again here.
  const ended = meta !== null && refKind(entity) === "visit" && meta.inferred.leftAt !== undefined;
  const unknown = meta ? meta.unknown.filter((f) => !said.includes(f) && !(ended && f === "outcome") && !((f === "startedAt" || f === "started_at") && meta.start !== "unknown")) : [];
  // A run first seen in a later record: its claim and start are the facts above ("Not recorded"), so its
  // placed start is said as what it is, the time of its first record, never as a start of its own.
  const firstSeen = meta !== null && refKind(entity) === "execution" && meta.start === "inferred";
  const placed = meta ? recordTimesWords({ start: firstSeen || (shown.start && meta.start === "unknown") ? "measured" : meta.start, end: ended || (shown.end && meta.end === "unknown") ? "measured" : meta.end }) : null;
  const missing = firstSeen ? [meta.unknown.includes("claimedAt") ? "claim" : null, (value as { startedAt?: number | null } | null)?.startedAt == null ? "start" : null].filter(Boolean) : [];
  const times = firstSeen
    ? [missing.length ? `Shown from its first record, as its ${missing.join(" and ")} ${missing.length > 1 ? "were" : "was"} not recorded` : "Shown from its first record", placed ? placed.toLowerCase() : null].filter(Boolean).join("; ")
    : placed;
  const fields = meta ? Object.entries(meta.fields).filter(([, a]) => a !== (meta.authority as string)) : [];
  const inferred = meta ? Object.entries(meta.inferred).filter(([field]) => !(ended && field === "leftAt")) : [];
  const authority = meta?.authority ?? latest?.authority ?? null;
  // Nothing stands behind it (a station across every ticket): no section that only says "Not recorded".
  if (!meta && !authority && !runtime) return null;
  return (
    <Section title="How this is known" id={`rec-${entity}`}>
      <Facts
        facts={[
          authority ? ["Source", <AuthorityBadge key="a" authority={authority} />] : null,
          times ? ["Times", times] : null,
          runtime ? ["Runtime", runtime] : null,
          fields.length ? ["Known otherwise", <span key="f">{fields.map(([f, a]) => `${fieldWord(f)}: ${(AUTHORITY_WORDS[a as keyof typeof AUTHORITY_WORDS]?.label ?? a).toLowerCase()}`).join("; ")}</span>] : null,
        ]}
      />
      {/* What no record gives, said in one sentence: never a bare "Not recorded" heading. */}
      {unknown.length ? <p className="mt-3 text-body-sm text-ink-muted">{missingSentence(unknown.map(fieldWord))}</p> : null}
      {inferred.length ? (
        <div className="mt-3">
          <p className="text-caption font-semibold text-ink">Inferred by the observer</p>
          <ul className="mt-0.5 list-disc pl-4 text-body-sm text-ink-muted">
            {inferred.map(([field, rule]) => (
              <li key={field}>
                {fieldWord(field)}: {RULE_WORDS[rule] ?? plainWords(rule).toLowerCase()}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </Section>
  );
}
