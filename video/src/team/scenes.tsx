import React from "react";
import { AbsoluteFill, Easing, interpolate, useCurrentFrame, useVideoConfig } from "remotion";
import { Callout, Mark, Scene, Screen, fade, rise, typed } from "../parts";
import { footage, has } from "../script";
import { c, mono } from "../theme";

export type Props = { voiceAt: number; cue: (phrase: string) => number };

const Light: React.FC<{ children: React.ReactNode }> = ({ children }) => <Scene bg={c.cream} base={c.cream}>{children}</Scene>;

const Chip: React.FC<{ children: React.ReactNode; style?: React.CSSProperties }> = ({ children, style }) => (
  <span style={{ fontFamily: mono, fontSize: 30, padding: "8px 20px", borderRadius: 10, background: c.ink, color: c.cream, ...style }}>{children}</span>
);

/** Screen footage whose speed is set so the clip fills its span, slowed or quickened only a little. */
const Shot: React.FC<{ clip: string; from: number; to: number; start?: number; zoom?: [number, number]; origin?: string; most?: number }> = ({ clip, from, to, start = 0, most = 1.25, ...rest }) => {
  const { fps } = useVideoConfig();
  const len = has(clip) ? footage[clip] - start : 0;
  const rate = len > 0 ? Math.min(most, Math.max(0.6, len / ((to - from) / fps))) : 1;
  return <Screen clip={clip} from={from} to={to} start={start} rate={rate} zoom={rest.zoom ?? [1, 1.04]} origin={rest.origin} />;
};

// The through-line: one plan's way to the merge, which moves on one step as the film does.
const STEPS = ["Plan", "Share", "Refine", "Ready", "Pull request", "Review", "Merged"];
const easeOut = Easing.bezier(0.2, 0, 0, 1);

/** Where along the chain the scene stands: [frame, step] keys, eased between. */
const usePlace = (keys: [number, number][]) => {
  const frame = useCurrentFrame();
  if (keys.length === 1) return keys[0][1];
  return interpolate(frame, keys.map((k) => k[0]), keys.map((k) => k[1]), { extrapolateLeft: "clamp", extrapolateRight: "clamp", easing: easeOut });
};

/** The chain across the top of every scene: steps passed are ink and filled, the current one terracotta, those to come outlined. */
const Chain: React.FC<{ keys: [number, number][]; brand?: boolean; show?: number }> = ({ keys, brand = true, show = 1 }) => {
  const frame = useCurrentFrame();
  const p = usePlace(keys);
  const here = Math.floor(p + 0.02);
  return (
    <div style={{ position: "absolute", top: 36, left: 64, right: 64, height: 46, display: "flex", alignItems: "center", gap: 40, opacity: show }}>
      {/* Without the brand the steps keep their place, so the chain does not jump at the cut. */}
      <div style={{ display: "flex", alignItems: "center", gap: 14, ...rise(frame, 2, 14, -16), ...(brand ? {} : { opacity: 0 }) }}>
        <Mark size={30} ink={c.ink} />
        <span style={{ fontSize: 26, fontWeight: 650, color: c.ink }}>MACH</span>
      </div>
      <div style={{ flex: 1, display: "flex", alignItems: "center", marginLeft: 40 }}>
        {STEPS.map((step, i) => {
          const reached = p >= i - 0.02;
          const current = here === i;
          const ink = current ? c.accent : reached ? c.ink : c.inkMuted;
          return (
            <React.Fragment key={step}>
              <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
                <span style={{ width: 14, height: 14, borderRadius: 7, boxSizing: "border-box", background: reached ? ink : "transparent", border: `2px solid ${reached ? ink : c.paperLine}` }} />
                <span style={{ fontSize: 25, fontWeight: current ? 700 : 550, color: ink, opacity: reached ? 1 : 0.62, whiteSpace: "nowrap" }}>{step}</span>
              </div>
              {i < STEPS.length - 1 ? (
                <div style={{ flex: 1, height: 2, margin: "0 18px", background: c.paperLine, position: "relative" }}>
                  <div style={{ position: "absolute", inset: 0, width: `${Math.min(1, Math.max(0, p - i)) * 100}%`, background: c.ink }} />
                </div>
              ) : null}
            </React.Fragment>
          );
        })}
      </div>
    </div>
  );
};

/** A drawn card in MACH's own style: white on cream, a hairline, a soft shadow. */
const card: React.CSSProperties = { background: "#fff", borderRadius: 18, border: `1px solid ${c.paperLine}`, boxShadow: "0 24px 70px rgba(20,20,19,.14)" };
/** The span a drawn part is on screen: in at `at`, out before the scene ends. */
const shown = (frame: number, at: number, end: number) => Math.min(fade(frame, at, 12), 1 - fade(frame, end - 14, 10));
const Id: React.FC<{ children: React.ReactNode; style?: React.CSSProperties }> = ({ children, style }) => (
  <span style={{ fontFamily: mono, fontSize: "0.84em", padding: "2px 10px", borderRadius: 7, background: c.paper, color: c.ink, ...style }}>{children}</span>
);

/** One of the people the film is about: a head and shoulders, no face. `lit` is the one the voice is speaking of. */
const Figure: React.FC<{ label: string; lit?: number; size?: number }> = ({ label, lit = 0, size = 64 }) => (
  <div style={{ display: "flex", flexDirection: "column", alignItems: "center", gap: 12, width: 220 }}>
    <svg width={size} height={size * 1.1} viewBox="0 0 60 66">
      <circle cx="30" cy="17" r="12" fill={lit > 0.5 ? c.accent : "none"} stroke={lit > 0.5 ? c.accent : c.ink} strokeWidth="3" />
      <path d="M 7 63 C 7 40, 53 40, 53 63 Z" fill={lit > 0.5 ? c.accent : "none"} stroke={lit > 0.5 ? c.accent : c.ink} strokeWidth="3" strokeLinejoin="round" />
    </svg>
    <span style={{ fontSize: 28, fontWeight: 600, color: c.ink, whiteSpace: "nowrap" }}>{label}</span>
  </div>
);
const PEOPLE = ["Plans", "Refines", "Runs the Factory", "Reviews"];

export const Title: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  const team = cue("A team has to share one");
  const first = 1 - fade(frame, team - 8, 8);
  return (
    <Light>
      <AbsoluteFill style={{ alignItems: "center", justifyContent: "center", flexDirection: "column", gap: 26 }}>
        <div style={{ display: "flex", alignItems: "center", gap: 30, ...rise(frame, 6, 20) }}>
          <Mark size={104} ink={c.ink} lit={fade(frame, 22, 14)} />
          <span style={{ fontSize: 132, fontWeight: 750, letterSpacing: 6, color: c.ink }}>MACH</span>
        </div>
        <div style={{ fontSize: 50, fontWeight: 600, color: c.inkMuted, ...rise(frame, 18, 16) }}>For a team</div>
        <div style={{ display: "flex", gap: 30, marginTop: 40 }}>
          {PEOPLE.map((who, i) => (
            <div key={who} style={i === 0 ? rise(frame, v, 14) : rise(frame, team + 4 + i * 6, 12)}>
              <Figure label={who} lit={i === 0 ? first : 0} />
            </div>
          ))}
        </div>
        <div style={{ position: "relative", height: 76, width: 1400, marginTop: 20 }}>
          <div style={{ position: "absolute", inset: 0, textAlign: "center", fontSize: 60, fontWeight: 650, color: c.ink, ...rise(frame, v, 14), opacity: fade(frame, v, 14) * first }}>One person can run a software factory.</div>
          <div style={{ position: "absolute", inset: 0, textAlign: "center", fontSize: 60, fontWeight: 650, color: c.ink, ...rise(frame, team, 14) }}>A team has to share one.</div>
        </div>
      </AbsoluteFill>
      <Chain brand={false} keys={[[0, -1]]} show={fade(frame, cue("This is MACH"), 20)} />
    </Light>
  );
};

export const Plan: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const { durationInFrames: end } = useVideoConfig();
  return (
    <Light>
      <Chain keys={[[v - 6, -1], [v + 18, 0]]} />
      <Shot clip="team-plan" from={0} to={end} />
      <Callout from={v + 6} to={cue("Epics, each") - 8} text="A plan nobody else can see yet" note="Only on this computer" />
      <Callout from={cue("Epics, each")} to={cue("Slices, most") - 8} text="Epics, each named for an outcome" note="Who sees a difference, and what you would show" />
      <Callout from={cue("Slices, most")} to={end - 16} text="Slices, held for later" note="Most of them only a title and a number" />
    </Light>
  );
};

export const Share: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const { durationInFrames: end } = useVideoConfig();
  return (
    <Light>
      <Chain keys={[[v - 6, 0], [v + 18, 1]]} />
      <Shot clip="team-share" from={0} to={end} />
      <Callout from={v + 6} to={cue("the whole plan") - 8} text="Share it before anything is ready" />
      <Callout from={cue("the whole plan")} to={cue("Nothing shared") - 8} text="The whole plan goes to the team" note="Every epic, every placeholder" />
      <Callout from={cue("Nothing shared")} to={end - 16} text="Nothing shared is approved" note="The builders leave it alone" />
    </Light>
  );
};

export const Refine: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const { durationInFrames: end } = useVideoConfig();
  const both = cue("And if two");
  return (
    <Light>
      <Chain keys={[[v - 6, 1], [v + 18, 2]]} />
      <Shot clip="team-refine" from={0} to={both} start={2.6} most={1.6} />
      <Shot clip="team-choose" from={both} to={end} start={0.3} />
      <Callout from={v + 6} to={cue("A colleague") - 8} text="Now the work divides" />
      <Callout from={cue("A colleague")} to={cue("You see who") - 8} text="A colleague refines a placeholder" />
      <Callout from={cue("You see who")} to={both - 8} text="You see who has what" note="All, or only yours" />
      <Callout from={both} to={end - 16} text="MACH keeps both, and you choose" note="When two of you change the same thing" />
    </Light>
  );
};

/** What `/mach progress` prints, in its own words (apps/mach/internal/factory/intake/progress.go), for the sample plan. */
const PROGRESS: [string, "head" | "epic" | "shipped" | "live" | "ready" | "proposed" | "sum" | "gap"][] = [
  ["Progress across 2 epic(s), from the slices' issues on GitHub (acme/team-space) and this machine's tickets, at 2026-12-16 15:40 UTC.", "head"],
  ["", "gap"],
  ["EPIC-001 Team membership (#2): 1 in progress, 1 ready, 1 shipped", "epic"],
  ["  SLICE-001 #3 Invite a teammate: shipped", "shipped"],
  ["  SLICE-002 #4 Remove a teammate: in progress, @erin-eng, building, last activity 2026-12-16 15:36 UTC", "live"],
  ["  SLICE-004 #6 Show pending invitations: ready", "ready"],
  ["  SLICE-003 #5 Invite by link: proposed, refined by @ben-pm", "proposed"],
  ["  SLICE-007 #12 Withdraw an invitation: proposed, refined by @ada-pm", "proposed"],
  ["  2 proposed: shared by product to refine, and built only once product marks them ready.", "sum"],
  ["", "gap"],
  ["EPIC-002 Billing for team admins (#10): nothing marked ready yet", "epic"],
  ["  SLICE-006 #11 Show the seat count: proposed", "proposed"],
  ["  1 proposed: shared by product to refine, and built only once product marks it ready.", "sum"],
];
const STATE_INK = { shipped: c.green, live: c.blue, ready: c.ink, proposed: c.inkMuted };

/** One line of progress, with its state word in the state's tone (the word carries it; the tone only helps). */
const ProgressLine: React.FC<{ text: string; kind: (typeof PROGRESS)[number][1] }> = ({ text, kind }) => {
  if (kind === "gap") return <div style={{ height: 18 }} />;
  if (kind === "head") return <div style={{ color: c.inkMuted }}>{text}</div>;
  if (kind === "epic") return <div style={{ fontWeight: 700 }}>{text}</div>;
  if (kind === "sum") return <div style={{ color: c.ink, background: "rgba(217,119,87,.1)", borderLeft: `4px solid ${c.accent}`, margin: "4px 0 0 10px", padding: "2px 14px" }}>{text.trim()}</div>;
  const [name, rest] = [text.slice(0, text.indexOf(": ") + 2), text.slice(text.indexOf(": ") + 2)];
  const word = rest.split(",")[0];
  const after = rest.slice(word.length);
  const refined = after.indexOf("refined by");
  return (
    <div style={{ paddingLeft: 28 }}>
      {name.trim()} <span style={{ color: STATE_INK[kind as keyof typeof STATE_INK], fontWeight: 700 }}>{word}</span>
      {refined >= 0 ? <>{after.slice(0, refined)}<span style={{ color: c.ink, fontWeight: 700 }}>{after.slice(refined)}</span></> : after}
    </div>
  );
};

export const Coming: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  const { durationInFrames: end } = useVideoConfig();
  const out = v + 26;
  return (
    <Light>
      <Chain keys={[[0, 2]]} />
      <div style={{ position: "absolute", left: 64, right: 64, top: 118, ...card, borderRadius: 16, overflow: "hidden", ...rise(frame, 0, 16, 20) }}>
        <div style={{ height: 50, background: c.paper, borderBottom: `1px solid ${c.paperLine}`, display: "flex", alignItems: "center", gap: 14, paddingLeft: 22, fontSize: 22, color: c.inkMuted }}>
          <span style={{ fontWeight: 650, color: c.ink }}>Claude Code</span><span>an engineer's terminal, team-space</span>
        </div>
        <div style={{ padding: "26px 34px 30px", fontFamily: mono, fontSize: 23.5, lineHeight: 1.55, color: c.ink, minHeight: 560 }}>
          <div><span style={{ color: c.accent }}>&gt; </span>{typed("/mach progress", frame, v - 6, 0.6)}{frame < out ? <span style={{ color: c.accent, opacity: frame % 20 < 10 ? 1 : 0 }}>▍</span> : null}</div>
          <div style={{ height: 14 }} />
          {PROGRESS.map(([line, kind], i) => (
            <div key={i} style={{ opacity: fade(frame, out + i * 5, 8) }}><ProgressLine text={line} kind={kind} /></div>
          ))}
        </div>
      </div>
      <Callout from={v + 6} to={cue("What is being built") - 8} text="The engineers see it too" note="/mach progress, in Claude Code" />
      <Callout from={cue("What is being built")} to={cue("No status meeting") - 8} text="Built, ready, and coming next" note="Epic by epic, with who is refining what" />
      <Callout from={cue("No status meeting")} to={end - 16} text="No status meeting" note="No snapshot document that drifts" />
    </Light>
  );
};

/** A drawn button: a person's act, named for what it does. Both choices look alike: MACH does not pick for you. */
const Act: React.FC<{ children: React.ReactNode; style?: React.CSSProperties }> = ({ children, style }) => (
  <span style={{ fontSize: 30, fontWeight: 650, color: c.ink, padding: "12px 30px", borderRadius: 12, border: `2px solid ${c.ink}`, background: "#fff", whiteSpace: "nowrap", ...style }}>{children}</span>
);

/** The warning shape: a diamond, as the Floor's "waiting" marks. */
const Diamond: React.FC<{ color: string; size?: number }> = ({ color, size = 18 }) => (
  <span style={{ display: "inline-block", width: size, height: size, background: color, transform: "rotate(45deg)", borderRadius: 3, flex: "none" }} />
);

const PARTS: [string, string[]][] = [
  ["Part 1: who is invited", ["FR-01", "FR-02", "FR-03", "INV-01"]],
  ["Part 2: what an admin can do", ["FR-04", "FR-05", "FR-06", "INV-02"]],
];

export const Size: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  const { durationInFrames: end } = useVideoConfig();
  const big = cue("And if the plan"), say = cue("MACH says so now"), cheap = cue("while splitting");
  return (
    <Light>
      <Chain keys={[[v - 6, 2], [v + 18, 3]]} />
      <AbsoluteFill style={{ alignItems: "center", paddingTop: 128, opacity: shown(frame, v - 10, end) }}>
        <div style={{ ...card, width: 1300, padding: "34px 48px 38px", ...rise(frame, v - 10, 16, 30) }}>
          <div style={{ display: "flex", alignItems: "center", gap: 16, fontSize: 26, color: c.inkMuted }}>
            <span style={{ fontWeight: 650, color: c.ink }}>Plan</span>
            <span>ticket <Id>14</Id> Show pending invitations, from <Id>SLICE-004</Id></span>
          </div>
          <div style={{ fontSize: 46, fontWeight: 720, color: c.ink, marginTop: 14 }}>14 tasks, test first</div>
          <div style={{ display: "flex", gap: 18, alignItems: "flex-start", marginTop: 24, padding: "20px 24px", borderRadius: 14, background: "rgba(201,154,58,.1)", border: `1.5px solid ${c.ochre}`, opacity: fade(frame, big, 12) }}>
            <div style={{ marginTop: 12 }}><Diamond color={c.ochre} /></div>
            <div style={{ fontSize: 32, lineHeight: 1.35, color: c.ink }}>
              <span style={{ fontWeight: 700 }}>Too big for one review. </span>
              This plan touches 58 product files in 14 tasks, past this project's size for one review (40 files).
            </div>
          </div>
          <div style={{ fontSize: 28, fontWeight: 650, color: c.ink, marginTop: 28, opacity: fade(frame, say, 12) }}>MACH suggests splitting the slice in two</div>
          <div style={{ display: "flex", gap: 24, marginTop: 14 }}>
            {PARTS.map(([name, ids], i) => (
              <div key={name} style={{ flex: 1, padding: "18px 22px", borderRadius: 14, border: `1px solid ${c.paperLine}`, background: c.cream, ...rise(frame, say + 6 + i * 8, 12) }}>
                <div style={{ fontSize: 26, fontWeight: 650, color: c.ink }}>{name}</div>
                <div style={{ display: "flex", gap: 10, marginTop: 12, flexWrap: "wrap" }}>
                  {ids.map((id) => <Id key={id} style={{ fontSize: 22 }}>{id}</Id>)}
                </div>
              </div>
            ))}
          </div>
          <div style={{ display: "flex", gap: 20, marginTop: 30, alignItems: "center" }}>
            <span style={rise(frame, cheap, 12)}><Act>Build it as planned</Act></span>
            <span style={rise(frame, cheap + 7, 12)}><Act>Split the slice</Act></span>
            <span style={{ fontSize: 26, color: c.inkMuted, marginLeft: 10, opacity: fade(frame, cheap + 16, 12) }}>Nothing is built until you choose.</span>
          </div>
        </div>
      </AbsoluteFill>
      <Callout from={v + 6} to={big - 8} text="Marked ready, the Factory plans it" />
      <Callout from={big} to={say - 8} text="Too big for one person to review?" />
      <Callout from={say} to={end - 16} text="MACH says so now" note="While splitting it is still cheap" />
    </Light>
  );
};

const READ: [string, string[]][] = [
  ["The list of pending invitations", ["src/invitations/pending.ts", "src/invitations/pending_query.sql"]],
  ["Who may see the list", ["src/invitations/access.ts"]],
  ["The page that shows it", ["web/team/PendingInvitations.tsx"]],
];

export const Request: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  const { durationInFrames: end } = useVideoConfig();
  const how = cue("and it opens with how"), order = cue("The product code first"), apart = cue("The tests, the contract");
  const head: React.CSSProperties = { fontSize: 30, fontWeight: 700, color: c.ink };
  return (
    <Light>
      <Chain keys={[[v - 6, 3], [v + 18, 4]]} />
      <AbsoluteFill style={{ alignItems: "center", paddingTop: 118, opacity: shown(frame, v - 10, end) }}>
        <div style={{ ...card, width: 1340, padding: "30px 48px 34px", ...rise(frame, v - 10, 16, 30) }}>
          <div style={{ display: "flex", alignItems: "center", gap: 14, fontSize: 25, color: c.inkMuted }}>
            <Mark size={26} ink={c.ink} />
            <span style={{ fontWeight: 650, color: c.ink }}>Pull request</span>
            <Id>#18</Id>
            <span>for ticket <Id>14</Id>, written by MACH</span>
          </div>
          <div style={{ fontSize: 44, fontWeight: 720, color: c.ink, marginTop: 10 }}>Show pending invitations</div>
          <div style={{ height: 1, background: c.paperLine, margin: "22px 0" }} />
          <div style={{ opacity: fade(frame, how, 12) }}>
            <div style={{ fontSize: 36, fontWeight: 720, color: c.ink }}>How to review this</div>
            <div style={{ fontSize: 27, lineHeight: 1.4, color: c.ink, marginTop: 8 }}>
              1,480 lines of product code in 31 files. The other 5,100 lines are tests (3,900), this slice's spec and MACH's records (900) and the API contract (300).
            </div>
          </div>
          <div style={{ ...head, marginTop: 24, opacity: fade(frame, order, 12) }}>Read in this order</div>
          {READ.map(([task, files], i) => (
            <div key={task} style={{ display: "flex", gap: 18, alignItems: "baseline", marginTop: 10, ...rise(frame, order + 8 + i * 8, 12) }}>
              <span style={{ fontSize: 26, fontWeight: 700, color: c.accent, width: 22 }}>{i + 1}</span>
              <span style={{ fontSize: 27, color: c.ink, width: 440, flex: "none" }}>{task}</span>
              <span style={{ display: "flex", flexDirection: "column", alignItems: "flex-start", gap: 8 }}>{files.map((f) => <Id key={f} style={{ fontSize: 21 }}>{f}</Id>)}</span>
            </div>
          ))}
          <div style={{ display: "flex", gap: 30, marginTop: 26, opacity: fade(frame, apart, 12) }}>
            <div style={{ flex: 1, padding: "16px 22px", borderRadius: 14, background: c.cream, border: `1px solid ${c.paperLine}` }}>
              <div style={{ ...head, fontSize: 27 }}>Contract</div>
              <div style={{ fontSize: 23, color: c.inkMuted, marginTop: 4 }}>300 lines, to check against the spec</div>
            </div>
            <div style={{ flex: 1, padding: "16px 22px", borderRadius: 14, background: c.cream, border: `1px solid ${c.paperLine}` }}>
              <div style={{ ...head, fontSize: 27 }}>Tests</div>
              <div style={{ fontSize: 23, color: c.inkMuted, marginTop: 4 }}>3,900 lines. MACH ran them: sample them</div>
            </div>
            <div style={{ flex: 1, padding: "16px 22px", borderRadius: 14, background: c.cream, border: `1px solid ${c.paperLine}` }}>
              <div style={{ ...head, fontSize: 27 }}>No need to read</div>
              <div style={{ fontSize: 23, color: c.inkMuted, marginTop: 4 }}>The spec and MACH's records</div>
            </div>
          </div>
        </div>
      </AbsoluteFill>
      <Callout from={v + 6} to={how - 8} text="One pull request per ticket" />
      <Callout from={how} to={order - 8} text="It opens with how to review it" />
      <Callout from={order} to={apart - 8} text="Product code first, in reading order" />
      <Callout from={apart} to={end - 16} text="Tests, contract and records set apart" />
    </Light>
  );
};

/** A colleague's review, in their words: quotations, attributed, on the lines they are about. */
const ReviewCard: React.FC<{ at: number; end: number }> = ({ at, end }) => {
  const frame = useCurrentFrame();
  const notes: [string, string, string][] = [
    ["src/invitations/pending.ts", "42", "Expired invitations still show here. Leave them out of the list."],
    ["web/team/PendingInvitations.tsx", "18", "Say who sent each invitation, not only when."],
  ];
  return (
    <AbsoluteFill style={{ alignItems: "center", paddingTop: 150, opacity: shown(frame, at, end) }}>
      <div style={{ ...card, width: 1240, padding: "32px 46px 36px", ...rise(frame, at, 16, 30) }}>
        <div style={{ display: "flex", alignItems: "center", gap: 18 }}>
          <span style={{ fontSize: 30, fontWeight: 700, color: c.ink }}>Review from @noor-eng</span>
          <span style={{ display: "inline-flex", alignItems: "center", gap: 10, fontSize: 25, fontWeight: 650, color: c.brick, padding: "5px 16px", borderRadius: 999, border: `1.5px solid ${c.brick}`, background: "rgba(178,52,63,.06)" }}>
            <svg width="20" height="20" viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" fill="none" stroke={c.brick} strokeWidth="2.2" /><line x1="5.5" y1="10" x2="14.5" y2="10" stroke={c.brick} strokeWidth="2.2" strokeLinecap="round" /></svg>
            Changes requested
          </span>
          <span style={{ fontSize: 24, color: c.inkMuted }}>on pull request <Id>#18</Id></span>
        </div>
        {notes.map(([file, line, words], i) => (
          <div key={file} style={{ marginTop: 26, ...rise(frame, at + 16 + i * 14, 12) }}>
            <div style={{ fontSize: 23, color: c.inkMuted }}><Id style={{ fontSize: 21 }}>{file}</Id> line {line}</div>
            <div style={{ marginTop: 10, paddingLeft: 22, borderLeft: `4px solid ${c.paperLine}`, fontSize: 32, lineHeight: 1.35, color: c.ink }}>
              “{words}”
              <div style={{ fontSize: 23, color: c.inkMuted, marginTop: 4 }}>@noor-eng</div>
            </div>
          </div>
        ))}
      </div>
    </AbsoluteFill>
  );
};

/** The two choices drawn beside the Floor's "Needs you": the review goes back, or a person merges anyway. */
const Choices: React.FC<{ at: number; to: number }> = ({ at, to }) => {
  const frame = useCurrentFrame();
  if (frame < at - 2 || frame > to + 12) return null;
  return (
    <div style={{ position: "absolute", right: 150, top: 755, ...card, padding: "22px 28px", display: "flex", flexDirection: "column", gap: 16, ...rise(frame, at, 14, 20), opacity: Math.min(fade(frame, at, 10), 1 - fade(frame, to, 10)) }}>
      <span style={{ fontSize: 26, color: c.inkMuted }}>A person chooses</span>
      <div style={{ display: "flex", gap: 16 }}>
        <Act style={{ fontSize: 28 }}>Send back with the review</Act>
        <Act style={{ fontSize: 28 }}>Merge anyway</Act>
      </div>
    </div>
  );
};

/** The ticket goes back to Build with the review, and comes forward again to Merge: one ticket, the same number. */
const BackAndOn: React.FC<{ at: number; end: number }> = ({ at, end }) => {
  const frame = useCurrentFrame();
  const stations = ["Plan", "Build", "Verify", "Review", "Merge"];
  const x0 = 260, gap = 350, y = 560;
  const xs = stations.map((_, i) => x0 + i * gap);
  const back = interpolate(frame, [at + 12, at + 34], [3, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp", easing: Easing.inOut(Easing.ease) });
  const on = interpolate(frame, [at + 46, at + 96], [1, 4], { extrapolateLeft: "clamp", extrapolateRight: "clamp", easing: Easing.inOut(Easing.ease) });
  const pos = frame < at + 46 ? back : on;
  const x = x0 + pos * gap;
  const merged = pos > 3.98;
  const returning = frame >= at + 12 && frame < at + 46;
  return (
    <AbsoluteFill style={{ opacity: shown(frame, at, end) }}>
      <svg width={1920} height={1080} style={{ position: "absolute", inset: 0 }}>
        <line x1={xs[0]} y1={y} x2={xs[4]} y2={y} stroke={c.paperLine} strokeWidth={4} />
        <line x1={xs[0]} y1={y} x2={Math.max(xs[0], x)} y2={y} stroke={c.ink} strokeWidth={4} />
        <path d={`M ${xs[3]} ${y - 40} C ${xs[3]} ${y - 170}, ${xs[1]} ${y - 170}, ${xs[1]} ${y - 40}`} fill="none" stroke={c.accent} strokeWidth={3} strokeDasharray="10 9" opacity={fade(frame, at + 6, 10)} />
        <path d={`M ${xs[1] - 11} ${y - 58} L ${xs[1]} ${y - 40} L ${xs[1] + 11} ${y - 58}`} fill="none" stroke={c.accent} strokeWidth={3} strokeLinecap="round" strokeLinejoin="round" opacity={fade(frame, at + 6, 10)} />
        {stations.map((s, i) => (
          <g key={s}>
            <circle cx={xs[i]} cy={y} r={12} fill={i === 4 && merged ? c.green : "#fff"} stroke={i === 4 && merged ? c.green : c.ink} strokeWidth={3} />
            <text x={xs[i]} y={y + 62} textAnchor="middle" fontSize={34} fontWeight={600} fill={c.ink} style={{ fontFamily: "inherit" }}>{s}</text>
          </g>
        ))}
      </svg>
      <div style={{ position: "absolute", left: xs[1] + (xs[3] - xs[1]) / 2 - 220, top: y - 250, width: 440, textAlign: "center", fontSize: 28, color: c.accent, fontWeight: 650, opacity: fade(frame, at + 6, 10) }}>with the review's comments</div>
      <div style={{ position: "absolute", left: x - 70, top: y - 36, width: 140, height: 72, borderRadius: 14, background: merged ? c.green : returning ? c.accent : c.ink, color: "#fff", display: "flex", alignItems: "center", justifyContent: "center", gap: 8, fontFamily: mono, fontSize: 30, boxShadow: "0 12px 30px rgba(20,20,19,.2)" }}>14</div>
      <div style={{ position: "absolute", left: xs[4] - 140, top: y + 92, width: 280, textAlign: "center", fontSize: 30, fontWeight: 700, color: c.green, opacity: merged ? fade(frame, at + 96, 10) : 0 }}>Merged</div>
    </AbsoluteFill>
  );
};

export const Review: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const { durationInFrames: end } = useVideoConfig();
  const stop = cue("MACH does not merge") - 14, back = cue("Their comments go back");
  return (
    <Light>
      <Chain keys={[[v - 6, 4], [v + 18, 5]]} />
      <ReviewCard at={v - 10} end={stop + 12} />
      <Shot clip="team-needs-you" from={stop} to={back} start={2.4} zoom={[1.02, 1.08]} origin="70% 10%" />
      <Choices at={stop + 14} to={back - 10} />
      <BackAndOn at={back} end={end} />
      <Callout from={v + 6} to={stop - 8} text="A colleague reviews it" note="The way your team already does" />
      <Callout from={stop + 6} to={back - 8} text="Changes asked for: MACH does not merge" />
      <Callout from={back + 4} to={end - 16} text="Their comments go back to the builder" note="On the same ticket" />
    </Light>
  );
};

const SEATS: { name: string; whose: string; finding: string; word: "Approves" | "Advisory note" }[] = [
  { name: "Architecture", whose: "MACH", finding: "The list reads the invitations index it already has.", word: "Approves" },
  { name: "Security", whose: "MACH", finding: "Only an admin of the team can read the list.", word: "Approves" },
  { name: "Product", whose: "MACH", finding: "Every requirement has a test that can fail.", word: "Approves" },
  { name: "team-panel", whose: "Your team's skill", finding: "Name the columns as our design system does.", word: "Advisory note" },
];

export const Panel: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  const { durationInFrames: end } = useVideoConfig();
  const own = cue("A skill your team wrote"), reading = cue("reading every change");
  return (
    <Light>
      <Chain keys={[[0, 5]]} />
      <AbsoluteFill style={{ alignItems: "center", paddingTop: 210, opacity: shown(frame, 0, end) }}>
        <div style={{ display: "flex", gap: 26, alignItems: "stretch" }}>
          {SEATS.map((s, i) => {
            const ours = i === 3;
            const at = ours ? v + 4 : 6 + i * 6;
            const finding = reading + 6 + i * 10;
            return (
              <React.Fragment key={s.name}>
                {ours ? <div style={{ width: 2, background: c.paperLine, margin: "0 8px", opacity: fade(frame, at, 12) }} /> : null}
                <div style={{ ...card, width: 380, padding: "28px 30px 30px", border: `${ours ? 2 : 1}px solid ${ours ? c.accent : c.paperLine}`, display: "flex", flexDirection: "column", ...rise(frame, at, 16, 30) }}>
                  <div style={{ fontSize: 23, color: c.inkMuted }}>{s.whose === "MACH" ? "MACH's seat" : s.whose}</div>
                  <div style={{ fontSize: 40, fontWeight: 720, color: c.ink, marginTop: 4, fontFamily: ours ? mono : undefined, ...(ours ? { fontSize: 34, fontWeight: 600, paddingTop: 4 } : {}) }}>{s.name}</div>
                  <div style={{ height: 34, marginTop: 10 }}>
                    {ours ? (
                      <span style={{ display: "inline-flex", alignItems: "center", gap: 8, fontSize: 23, fontWeight: 650, color: c.blue, padding: "3px 14px", borderRadius: 999, border: `1.5px solid ${c.blue}`, opacity: fade(frame, own + 10, 12) }}>
                        <svg width="16" height="16" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6.5" fill="none" stroke={c.blue} strokeWidth="2" /><line x1="8" y1="7" x2="8" y2="11.5" stroke={c.blue} strokeWidth="2" strokeLinecap="round" /><circle cx="8" cy="4.6" r="1.2" fill={c.blue} /></svg>
                        Advisory
                      </span>
                    ) : null}
                  </div>
                  <div style={{ height: 1, background: c.paperLine, margin: "18px 0" }} />
                  <div style={{ minHeight: 190, ...rise(frame, finding, 12) }}>
                    <div style={{ display: "flex", alignItems: "center", gap: 10, fontSize: 26, fontWeight: 700, color: ours ? c.blue : c.green }}>
                      {ours ? <Diamond color={c.blue} size={13} /> : <svg width="22" height="22" viewBox="0 0 22 22"><circle cx="11" cy="11" r="10" fill={c.green} /><path d="M 6.5 11.5 L 9.6 14.4 L 15.5 8" fill="none" stroke="#fff" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" /></svg>}
                      {s.word}
                    </div>
                    <div style={{ fontSize: 27, lineHeight: 1.35, color: c.ink, marginTop: 10 }}>{s.finding}</div>
                  </div>
                </div>
              </React.Fragment>
            );
          })}
        </div>
        <div style={{ display: "flex", gap: 26, marginTop: 22, fontSize: 26, color: c.inkMuted }}>
          <span style={{ width: 380 * 3 + 26 * 2, textAlign: "center", opacity: fade(frame, 20, 12) }}>The three seats MACH brings</span>
          <span style={{ width: 18 }} />
          <span style={{ width: 380, textAlign: "center", opacity: fade(frame, own, 12) }}>A seat your team wrote</span>
        </div>
      </AbsoluteFill>
      <Callout from={v + 6} to={own - 8} text="Your own review rules, on MACH's panel" />
      <Callout from={own} to={end - 16} text="A skill your team wrote" note="Advisory, unless your project says it counts" />
    </Light>
  );
};

/** The chain again, larger: one ticket's way from the plan to the merge. */
const Line: React.FC<{ at: number; go: number }> = ({ at, go }) => {
  const frame = useCurrentFrame();
  const x0 = 330, gap = 210, y = 470;
  const xs = STEPS.map((_, i) => x0 + i * gap);
  const p = interpolate(frame, [go, go + 60], [0, STEPS.length - 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp", easing: Easing.inOut(Easing.ease) });
  const last = xs[xs.length - 1];
  return (
    <svg width={1920} height={1080} style={{ position: "absolute", inset: 0, opacity: fade(frame, at, 14) }}>
      <line x1={x0} y1={y} x2={last} y2={y} stroke={c.paperLine} strokeWidth={3} />
      <line x1={x0} y1={y} x2={x0 + p * gap} y2={y} stroke={c.ink} strokeWidth={3} />
      {STEPS.map((step, i) => {
        const reached = p >= i - 0.02;
        const current = Math.floor(p + 0.02) === i;
        const ink = current ? (i === STEPS.length - 1 ? c.green : c.accent) : reached ? c.ink : c.inkMuted;
        return (
          <g key={step}>
            <circle cx={xs[i]} cy={y} r={11} fill={reached ? ink : c.cream} stroke={reached ? ink : c.paperLine} strokeWidth={3} />
            <text x={xs[i]} y={y - 34} textAnchor="middle" fontSize={32} fontWeight={current ? 720 : 600} fill={ink} style={{ fontFamily: "inherit" }}>{step}</text>
          </g>
        );
      })}
    </svg>
  );
};

export const Close: React.FC<Props> = ({ voiceAt: v, cue }) => {
  const frame = useCurrentFrame();
  return (
    <Light>
      <AbsoluteFill style={{ alignItems: "center", flexDirection: "column" }}>
        <div style={{ display: "flex", alignItems: "center", gap: 26, marginTop: 170, ...rise(frame, v - 6, 16) }}>
          <Mark size={92} ink={c.ink} />
          <span style={{ fontSize: 116, fontWeight: 750, letterSpacing: 6, color: c.ink }}>MACH</span>
        </div>
      </AbsoluteFill>
      <Line at={v} go={cue("One ticket")} />
      <div style={{ position: "absolute", top: 596, width: "100%", display: "flex", justifyContent: "center", gap: 18 }}>
        {PEOPLE.map((who, i) => (
          <div key={who} style={{ ...rise(frame, cue("however many") + i * 5, 12), transform: `${rise(frame, cue("however many") + i * 5, 12).transform} scale(0.8)` }}>
            <Figure label={who} size={54} />
          </div>
        ))}
      </div>
      <div style={{ position: "absolute", top: 776, width: "100%", textAlign: "center", fontSize: 46, fontWeight: 650, color: c.ink, ...rise(frame, v, 14) }}>
        One plan. One line. One ticket from the idea to the merge.
      </div>
      <div style={{ position: "absolute", top: 876, width: "100%", display: "flex", justifyContent: "center", alignItems: "center", gap: 16, fontSize: 40, color: c.inkMuted, ...rise(frame, cue("All in"), 14) }}>
        All in <Chip>Claude Code</Chip>
      </div>
    </Light>
  );
};
