/**
 * The keyboard help (`?`): every shortcut, rendered from the same table the handler uses, plus the
 * legend of the Line's ticket states and the inspector's badges.
 */
import { type RefObject } from "react";
import { Dialog, DialogContent, Kbd } from "@mach/ui";
import { wallMoment } from "./time";
import { activeCanvas, KEYMAP, type KeyBinding } from "./keyboard";
import { StateGlyph } from "./glyphs";
import { AuthorityBadge, TelemetryBadge } from "./inspector/parts";
import { SourceGlyph } from "./SourceBadge";
import { StatePill } from "../line/Marks";

const GROUPS: KeyBinding["group"][] = ["Workspaces", "Panels", "Line", "Floor"];
/** What each group is, where it is not obvious. */
const GROUP_NOTES: Partial<Record<KeyBinding["group"], string>> = {
  Line: "With a ticket's row focused.",
  Floor: "While the Floor (2) is up; T, F and Shift+F do nothing elsewhere. The arrows, zoom and pan keys work while the Atlas has focus.",
};

/**
 * The examples of times, written by the same formatter every moment in the app goes through
 * (`wallMoment`, shell/time.ts), so Help never shows a format the screens do not: a moment today at 14:53, one
 * yesterday at 20:02, and one three days back at 20:02 with its age.
 */
export function timeExamples(now: number = Date.now()): { readonly today: string; readonly yesterday: string; readonly older: string } {
  const at = (daysBack: number, h: number, m: number) => {
    const d = new Date(now);
    d.setDate(d.getDate() - daysBack);
    d.setHours(h, m, 0, 0);
    return d.getTime();
  };
  const older = wallMoment(at(3, 20, 2), "minute", now);
  return { today: wallMoment(at(0, 14, 53), "minute", now).text, yesterday: wallMoment(at(1, 20, 2), "minute", now).text, older: older.age ? `${older.text} · ${older.age}` : older.text };
}

function Keys({ keys }: { keys: string[] }) {
  return (
    <span className="flex flex-wrap items-center justify-end gap-1">
      {keys.map((k, i) => (
        <span key={k} className="inline-flex items-center gap-1">
          {i > 0 ? <span className="text-caption text-ink-subtle">/</span> : null}
          {(k.length > 1 ? k.split("+") : [k]).map((part, j) => (
            <span key={part + j} className="inline-flex items-center gap-0.5">
              {j > 0 ? <span className="text-caption text-ink-subtle">+</span> : null}
              <Kbd>{part}</Kbd>
            </span>
          ))}
        </span>
      ))}
    </span>
  );
}

export function HelpSheet({ open, onOpenChange, opener }: { open: boolean; onOpenChange: (open: boolean) => void; opener?: RefObject<Element | null> }) {
  // DialogContent returns focus to whatever had it when the sheet opened, by key or by button, but only
  // to an HTML element (@mach/ui focus-return.ts checks `instanceof HTMLElement`). The Atlas's entities
  // are SVG elements, so the shell's record of the opener is used for those. An opener a view re-rendered away goes back to that
  // view's canvas rather than to the design system's fallback (<main>, here the whole stage).
  const times = timeExamples();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        width="lg"
        onCloseAutoFocus={(event) => {
          const back = opener?.current;
          if (back instanceof SVGElement && back.isConnected && !back.closest("[inert]")) {
            event.preventDefault();
            back.focus();
            return;
          }
          const canvas = activeCanvas();
          if (back instanceof Element && !back.isConnected && canvas) {
            event.preventDefault();
            canvas.focus();
          }
        }}
        title="Keyboard, legend and display" description="Every shortcut in the Factory Floor. The view keys under Line and Floor work while that part has focus.">
        {/* Scrolls on short windows, so it takes focus for keyboard scrolling. */}
        {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex */}
        <div tabIndex={0} role="region" aria-label="Shortcuts and legend" className="grid min-h-0 gap-x-8 gap-y-5 overflow-y-auto px-6 pb-6 pt-4 outline-none focus-visible:outline-2 focus-visible:outline-solid focus-visible:-outline-offset-2 focus-visible:outline-focus md:grid-cols-2">
          {GROUPS.map((group) => (
            <section key={group} aria-labelledby={`keys-${group.replace(/\s+/g, "-")}`}>
              <h3 id={`keys-${group.replace(/\s+/g, "-")}`} className="mb-2 text-label text-ink">
                {group}
              </h3>
              {GROUP_NOTES[group] ? <p className="-mt-1 mb-2 text-caption text-ink-subtle">{GROUP_NOTES[group]}</p> : null}
              <dl className="flex flex-col gap-1.5">
                {KEYMAP.filter((k) => k.group === group).map((k) => (
                  <div key={k.action} className="grid grid-cols-[1fr_auto] items-center gap-3 border-b border-line pb-1.5 last:border-b-0">
                    <dt className="text-body-sm text-ink-muted">{k.action}</dt>
                    <dd>
                      <Keys keys={k.keys} />
                    </dd>
                  </div>
                ))}
              </dl>
            </section>
          ))}
          <section aria-labelledby="sources" className="md:col-span-2">
            <h3 id="sources" className="mb-2 text-label text-ink">
              Where what you see comes from
            </h3>
            <ul className="grid gap-x-6 gap-y-1.5 text-body-sm text-ink-muted">
              <li className="flex items-start gap-2">
                <span className="mt-1 text-factory-live">
                  <SourceGlyph source="live" />
                </span>
                <span>
                  <strong className="text-ink">Live Factory</strong>: real execution, read by the observer from this project's Factory files as it happens. The connection badge beside it says whether it is live, reconnecting or stale; when stale, everything is shown as last seen and time stops at the last confirmed moment. When nothing has been recorded for over ten minutes and no Factory is running here, what was open is shown as it was at the last record, and its length is measured to that record: nothing is said to be at work.
                </span>
              </li>
              <li className="flex items-start gap-2">
                <span className="mt-1 text-warning-ink">
                  <SourceGlyph source="simulation" />
                </span>
                <span>
                  <strong className="text-ink">Simulation</strong>: a recorded scenario of invented work, running on its own, for demonstration. Never real execution. Shown when no observer answers, and said so.
                </span>
              </li>
              <li>
                The Factory Floor shows the Factory at work and the history it recorded. Where a ticket waits for a person, it records that person's decision (approve, send back, carry on, merge), and it can stop the Factory's running work or close itself; MACH carries each out, as in Claude Code. It never starts, enables or schedules a Factory: /mach pull in Claude Code does that.
              </li>
              <li>
                Times of real history are in your own time zone, with the date: “{times.today}”, “{times.yesterday}”, “{times.older}”. Hover over a time for the full date, time and zone. A history that is partial (some of it could not be received) or reconstructed (seeded from a snapshot) says so beside the source badge.
              </li>
            </ul>
          </section>
          <section aria-labelledby="legend" className="md:col-span-2">
            <h3 id="legend" className="mb-2 text-label text-ink">
              Reading the Line and the inspector
            </h3>
            <ul className="grid gap-x-6 gap-y-1.5 text-body-sm text-ink-muted sm:grid-cols-2">
              <li className="flex items-center gap-2">
                <StatePill state="working" /> a station is at work on it now, and says what it is doing
              </li>
              <li className="flex items-center gap-2">
                <StatePill state="held" /> nothing is at work on it and nothing is needed from you; its own word says why, such as “Sent back to Build” or “Building at the last record” (dashed)
              </li>
              <li className="flex items-center gap-2">
                <StatePill state="person" /> a person must decide (a diamond)
              </li>
              <li className="flex items-center gap-2">
                <StatePill state="stopped" /> the line stopped work on it (square)
              </li>
              <li className="flex items-center gap-2">
                <StatePill state="parked" /> a person parked it: nothing starts it until a person takes it up (a ring with two bars)
              </li>
              <li className="flex items-center gap-2">
                <StatePill state="landed" /> merged (a tick)
              </li>
              <li>A dashed arc on a row: work sent back to an earlier station, with how many times.</li>
              <li className="flex items-center gap-2">
                <StateGlyph state="active" size={12} /> In the inspector: at work; <StateGlyph state="succeeded" size={12} /> passed; <StateGlyph state="failed" size={12} /> failed
              </li>
              <li className="flex items-center gap-2">
                <AuthorityBadge authority="authoritative" /> MACH recorded it as it decided it
              </li>
              <li className="flex items-center gap-2">
                <AuthorityBadge authority="observed" /> Seen as Claude Code ran the work; MACH did not decide it
              </li>
              <li className="flex items-center gap-2">
                <AuthorityBadge authority="reconstructed" /> Derived afterwards by the observer
              </li>
              <li className="flex items-center gap-2">
                <AuthorityBadge authority="simulated" /> Invented by the simulation
              </li>
              <li>Times are shown as recorded. A time that is not what it looks like says so: an arrival time, one bounded between other records, or one the observer placed. In a pane, a value no record gives is left out of its facts, and “How this is known” at the foot of the pane names it once; in Analytics, a figure no record gives reads “not recorded”, never 0.</li>
              <li>A workflow agent's tool calls are a count and its last tool's name: each call is not observable, so none is drawn.</li>
              <li className="flex items-center gap-2">
                <TelemetryBadge telemetry="exists" /> Simulation: MACH records this today
              </li>
              <li className="flex items-center gap-2">
                <TelemetryBadge telemetry="derivable" /> Simulation: on disk; the observer could work it out
              </li>
              <li className="flex items-center gap-2">
                <TelemetryBadge telemetry="missing" /> Simulation: not recorded anywhere today
              </li>
            </ul>
          </section>
        </div>
      </DialogContent>
    </Dialog>
  );
}
