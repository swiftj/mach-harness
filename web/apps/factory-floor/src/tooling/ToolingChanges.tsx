/**
 * Tooling changes (MACH 0.50.2), under "What just happened" in the Line's side panel: the changes to the project's
 * tooling a person landed without a ticket, newest first. They are not steps of a ticket, so the event history holds
 * none of them; they are read from the observer (`/api/v1/tooling`) while the panel shows, and again every half
 * minute. Nothing is shown when there are none, in the Simulation, or with an observer from before the route.
 *
 * Each change says when, who, what it does (the person's words, as a quotation), which files, the commit, how lint
 * and the tests ended, the person's reason when it landed with a check not passing, and links its pull request.
 */
import { useEffect, useState } from "react";
import { useSceneStore } from "../scene";
import { useSource } from "../shell/source/context";
import type { ObserverClient } from "../live/observer";
import { UncheckedText } from "../text/UncheckedText";
import { When } from "../shell/When";
import { checksWords, hiddenFilesWords, landedByWords, notPassing, pullRequestWords, readTooling, type ToolingChange, type ToolingList } from "./model";

/** Read again this often while the panel shows. */
const EVERY_MS = 30_000;
/** Characters of the person's words shown before "Show all". */
const WORDS_MAX = 300;

/** The recent tooling changes, or null until read (and when there is nothing to read). */
export function useToolingChanges(client: ObserverClient | null | undefined, live: boolean): ToolingList | null {
  // Kept with the client it came from, so an answer from another observer is never shown.
  const [read, setRead] = useState<{ readonly client: ObserverClient; readonly list: ToolingList } | null>(null);
  const on = live && !!client?.tooling;
  useEffect(() => {
    if (!on || !client?.tooling) return;
    const ask = client.tooling.bind(client);
    const ctl = new AbortController();
    let timer: ReturnType<typeof setTimeout> | null = null;
    const once = async () => {
      try {
        const list = readTooling(await ask(ctl.signal));
        if (!ctl.signal.aborted) setRead({ client, list });
      } catch {
        // Not read this time (an observer from before the route, or busy): the last answer stands; asked again below.
      }
      if (!ctl.signal.aborted) timer = setTimeout(() => void once(), EVERY_MS);
    };
    void once();
    return () => {
      ctl.abort();
      if (timer !== null) clearTimeout(timer);
    };
  }, [client, on]);
  return on && read && read.client === client ? read.list : null;
}

function Change({ c }: { c: ToolingChange }) {
  const hidden = hiddenFilesWords(c.filesHidden);
  return (
    <li className="py-2 text-body-sm" data-tooling-change="">
      <p className="text-ink" data-tooling-by="">
        <span className="font-semibold">{landedByWords(c)}</span>
        {c.at !== null ? (
          <span className="text-ink-muted">
            {", "}
            <When t={c.at} inline />
          </span>
        ) : null}
      </p>
      {c.why ? (
        <blockquote className="mt-1 border-l-2 border-line-strong pl-2 italic text-ink" data-tooling-why="">
          <UncheckedText text={c.why} max={WORDS_MAX} />
        </blockquote>
      ) : null}
      {c.files.length || hidden ? (
        <p className="mt-1 break-words font-mono text-[12px] text-ink-muted" data-tooling-files="">
          {c.files.join(", ")}
          {hidden ? <span className="font-sans">{c.files.length ? `, ${hidden}` : hidden}</span> : null}
        </p>
      ) : null}
      <p className="mt-1 text-ink-muted" data-tooling-checks="">
        {c.commit ? (
          <>
            {"Commit "}
            <span className="font-mono text-[12px] text-ink">{c.commit}</span>
            {c.branch ? (
              <>
                {" on "}
                <span className="font-mono text-[12px] text-ink">{c.branch}</span>
              </>
            ) : null}
            {". "}
          </>
        ) : null}
        {checksWords(c)}
      </p>
      {c.anyway ? (
        <div className="mt-1" data-tooling-anyway="">
          <p className="text-ink">{notPassing(c) ? "Landed with a check not passing. Their reason:" : "Their reason to land it anyway:"}</p>
          <blockquote className="mt-0.5 border-l-2 border-line-strong pl-2 italic text-ink">
            <UncheckedText text={c.anyway} max={WORDS_MAX} />
          </blockquote>
        </div>
      ) : null}
      {c.pullRequest ? (
        <p className="mt-1">
          <a href={c.pullRequest} target="_blank" rel="noreferrer noopener" className="font-semibold text-accent-ink underline underline-offset-2" data-tooling-pr="">
            {pullRequestWords(c.pullRequest)}
          </a>
        </p>
      ) : null}
      {c.next ? (
        <p className="mt-1 text-ink-muted" data-tooling-next="">
          <UncheckedText text={c.next} />
        </p>
      ) : null}
    </li>
  );
}

/** The list itself, for a reply already read; null when there are no changes. */
export function ToolingChangesList({ list }: { list: ToolingList | null }) {
  if (!list || list.items.length === 0) return null;
  return (
    <section className="mt-6" data-tooling-changes="" aria-labelledby="tooling-changes-heading">
      <h4 id="tooling-changes-heading" className="text-label text-ink-muted">
        Tooling changes
      </h4>
      <p className="mt-0.5 text-body-sm text-ink-muted">Changes to the project's tooling landed without a ticket. Newest first.</p>
      <ul className="mt-2 divide-y divide-line border-y border-line">
        {list.items.map((c, i) => (
          <Change key={`${c.commit ?? ""}:${c.at ?? ""}:${i}`} c={c} />
        ))}
      </ul>
      {list.more ? <p className="mt-2 text-caption text-ink-subtle">Older changes are in the project's .factory/tooling.jsonl.</p> : null}
    </section>
  );
}

/** The recent tooling changes on the Live Factory; nothing when there are none. */
export function ToolingChanges() {
  const { client } = useSource();
  const live = useSceneStore((s) => s.source === "live");
  return <ToolingChangesList list={useToolingChanges(client, live)} />;
}
