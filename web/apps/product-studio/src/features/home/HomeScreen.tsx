import { createContext, useContext, useEffect, useId, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { ArrowDown, ArrowRight, ArrowUp, CircleAlert, Feather, Plus, Share2 } from "lucide-react";
import {
  ArtifactId,
  Banner,
  Button,
  Disclosure,
  EpicStatusPill,
  ErrorState,
  Heading,
  Page,
  Skeleton,
  SkeletonText,
  SliceGithubPills,
  SliceStatusPill,
  Text,
  cn,
  describeError,
  formatWhen,
  plural,
  toast,
  builderStates,
  type NextAction,
  type OrderRow,
  type StatusSliceRow,
  type Refresh,
  type Status,
  type StatusEpicRow,
} from "@mach/ui";
import { failureText, type OperationArgs } from "@mach/ui/api";
import { client } from "../../api/client";
import { toApiError } from "../../api/session";
import { useRefresh, useStatus } from "../../api/store";
import { describePath, titleFor } from "../../api/describe";
import { nextActions, routeFor } from "../../api/nextActions";
import { destinations } from "../registry";
import { useRequestList } from "../../shared/useRequestList";
import { NewSliceDialog } from "../roadmap/NewSliceDialog";
import { SmallChangeLabel } from "../small-change/SmallChangeLabel";
import type { StartAs } from "../small-change/model";
import { IssueLink, IssueNumber, IssueText } from "../../shared/IssueLink";
import { EpicNumberTakenNotice } from "../../shared/NumberTakenNotice";
import { RenumberDialog } from "../../shared/RenumberDialog";
import { AnswerQuestionDialog } from "../../shared/BuildersQuestion";
import { SliceTimes } from "../../shared/SliceTimes";
import { EpicSheet } from "../vision/EpicSheet";
import { SplitEpicDialog } from "../vision/SplitEpicDialog";
import { scopeNotesOf } from "../vision/scope";
import { ScopeFacts, ScopeNotes } from "../../shared/ScopeNotes";
import { BringingIn, StartScreen } from "./start/StartScreen";
import { projectEntry } from "./start/model";
import { joining, startJoin, useJoin, useStartAnyway } from "../../api/join";
import { ShapeCarryOn } from "../shape/shell/ShapeCarryOn";
import { Fold } from "../../shared/layout/Fold";
import { ContextRow, OnePane, WorkScreen } from "../../shared/layout/WorkScreen";
import { doneWhenLabel } from "./model";
import { ProjectStartNotice } from "../../shared/ProjectStartNotice";
import { FromGithubPanel } from "../../shared/FromGithubPanel";
import { CloseProjectIssues } from "../../shared/CloseProjectIssue";
import { ImportUnfinishedNotice } from "../../shared/ImportUnfinishedNotice";
import { approverWords, numberTakenLine, teamNotices } from "../../shared/team";
import { useOperation } from "../../api/useOperation";
import { ShareDialog } from "./ShareDialog";
import { SliceMenu } from "./SliceMenu";
import { PlaceholdersDialog } from "./PlaceholdersDialog";
import { SharedPills, SharingNotes } from "./SharedParts";
import {
  PLACEHOLDERS_LABEL,
  SHARE_EPIC_LABEL,
  SHARE_LABEL,
  assignedWords,
  epicSharing,
  mineByEpic,
  notSharedLine,
  pillsGithub,
  sliceSharing,
  type ShareScope,
} from "./sharing";

/** What the slice rows need to show and offer sharing (0.53.0): this visit's refresh, the account when known, the dialog. */
interface Sharing {
  refresh: Refresh | null;
  me: string | null;
  openShare: (scope: ShareScope) => void;
}
const SharingContext = createContext<Sharing>({ refresh: null, me: null, openShare: () => undefined });

/** Refresh once per visit, when the project home first opens. */
let refreshedThisVisit = false;

export function HomeScreen() {
  const status = useStatus();
  const refresh = useRefresh();
  const join = useJoin();
  const anyway = useStartAnyway();
  const needsJoin = status.data ? projectEntry(status.data, anyway) === "join" : null;

  useEffect(() => {
    // Once the status says what is here: a project to bring in from GitHub is brought in first (its last batch is the
    // refresh); otherwise this visit's refresh.
    if (refreshedThisVisit || needsJoin === null) return;
    refreshedThisVisit = true;
    if (needsJoin) void startJoin();
    else void refresh.run();
  }, [refresh, needsJoin]);

  if (joining(join)) return <BringingIn join={join} />;

  if (!status.data && (status.loading || (!status.error && !status.data))) return <HomeSkeleton />;
  if (!status.data && status.error) {
    const { title, message } = describeError(status.error);
    return (
      <Page width="reading">
        <h1 className="sr-only">Project home</h1>
        <ErrorState icon={<CircleAlert />} title={title} message={message} action={<Button onClick={() => void status.reload()}>Try again</Button>} />
      </Page>
    );
  }
  const data = status.data as Status;
  if (!data.project) return <StartScreen status={data} />;
  return <ProjectHome status={data} />;
}

/**
 * The project home: what the product is for, the way to everything else, the one most useful next
 * step the engine reports, anything waiting for the PM's answer, then each epic with its slices.
 */
function ProjectHome({ status }: { status: Status }) {
  const project = status.project!;
  const refresh = useRefresh();
  const requests = useRequestList();
  const navigate = useNavigate();
  const [newSlice, setNewSlice] = useState<{ epicId: string | null; start?: StartAs } | null>(null);
  const [renumber, setRenumber] = useState<string | null>(null);
  const [addEpic, setAddEpic] = useState(false);
  const [answer, setAnswer] = useState<string | null>(null);
  const [answerError, setAnswerError] = useState<ReturnType<typeof failureText> | null>(null);
  const [share, setShare] = useState<ShareScope | null>(null);
  const [placeholders, setPlaceholders] = useState(false);
  const [view, setView] = useState<"all" | "mine">("all");
  const statusAt = useStatus().at;
  const mine = useOperation("status", view === "mine" ? { mine: true } : null);
  const reloadMine = mine.reload;
  useEffect(() => {
    // Read again after anything changed the workspace (an act reloads the shared status).
    if (view === "mine") reloadMine();
  }, [statusAt, view, reloadMine]);
  const me = mine.data?.mine?.login ?? null;
  const [next] = nextActions(status);
  const shareLine = notSharedLine(status);

  const runRoute = (action: NextAction) => {
    if (action.kind === "share_plan") {
      setShare({ kind: "plan" });
      return;
    }
    const route = routeFor(action);
    if (route.type === "navigate") void navigate(route.to, route.state ? { state: route.state } : undefined);
    else if (route.type === "new-slice") setNewSlice({ epicId: route.epicId });
    else if (route.type === "add-epic") setAddEpic(true);
    else if (route.type === "answer-question") {
      const row = status.slices.find((s) => s.slice_id === route.sliceId);
      if (row && !row.editable) setAnswer(route.sliceId);
      else void navigate(`/slices/${route.sliceId}/interview`, { state: { answer: true } });
    } else setRenumber(route.id);
  };

  // Requests from GitHub issues: only for a project whose shared repository is on GitHub (the engine
  // reports no repository otherwise), counted as the Decisions screen counts them.
  const requestCount = requests.data?.repository ? requests.data.items.length : 0;
  const known = new Set(status.epics.map((e) => e.epic_id));
  const orphans = status.slices.filter((s) => !known.has(s.epic_id));

  return (
    <WorkScreen
      header={
        <ContextRow
          title={project.name}
          trail={project.issue ? <IssueNumber number={project.issue} url={project.url} /> : null}
          below={
            <div className="flex flex-col gap-2 pb-3">
              <Text tone="muted" className="max-w-reading">
                {project.vision}
              </Text>
              <nav aria-label="Project">
                <ul className="flex flex-wrap items-center gap-x-5 gap-y-1 text-body-sm">
                  <li>
                    <button type="button" onClick={() => setAddEpic(true)} className="rounded-xs font-semibold text-accent-ink underline-offset-2 hover:underline">
                      Add an epic
                    </button>
                  </li>
                  <RowLink to="/vision">Edit the vision and outcomes</RowLink>
                  <li>
                    <button type="button" onClick={() => setPlaceholders(true)} className="rounded-xs font-semibold text-accent-ink underline-offset-2 hover:underline">
                      {PLACEHOLDERS_LABEL}
                    </button>
                  </li>
                  {requestCount > 0 ? <RowLink to="/inbox">{plural(requestCount, "request")} from other people</RowLink> : null}
                  {destinations
                    .filter((d) => d.to !== "/vision")
                    .map((d) => (
                      <RowLink key={d.to} to={d.to}>
                        {d.label}
                      </RowLink>
                    ))}
                </ul>
              </nav>
            </div>
          }
        />
      }
    >
      <OnePane label="Next steps, epics and slices">
        <SharingContext.Provider value={{ refresh: refresh.data, me, openShare: setShare }}>
        <div className="flex flex-col gap-8">
          {/* 0.53.0: what is only on this computer, in MACH's sentence, with the one act; unless that is already the next step. */}
          {shareLine && next?.kind !== "share_plan" ? <ShareLine note={shareLine} onShare={() => setShare({ kind: "plan" })} /> : null}

          {/* The one act first: the engine's most useful next step. Then what waits for an answer, then the epics. */}
          {next ? <CarryOn action={next} onGo={() => runRoute(next)} /> : null}

          <Notices status={status} refresh={refresh.data} refreshError={refresh.error ? describeError(refresh.error).message : null} onRetry={() => void refresh.run()} />

          <ShapeCarryOn status={status} />

          <FromGithubPanel status={status} refresh={refresh.data} />

          <IdeasOnGithub status={status} />

          <section aria-labelledby="epics-title" className="flex flex-col gap-8">
            <div className="-mb-4 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
              <Heading level={2} size="title-3" id="epics-title" className="sr-only">
                Epics and their slices
              </Heading>
              {status.epics.length ? <WhichSlices value={view} onChange={setView} /> : null}
            </div>
            {view === "mine" ? (
              <MineView status={status} mine={mine} />
            ) : status.epics.length ? (
              status.epics.map((epic) => (
                <EpicBlock
                  key={epic.epic_id}
                  epic={epic}
                  status={status}
                  onAddSlice={(start) => setNewSlice({ epicId: epic.epic_id, start })}
                />
              ))
            ) : (
              <div className="flex flex-col items-start gap-3 rounded-md border border-dashed border-line-strong px-5 py-5">
                <Text>No epics yet. An epic is an outcome a stakeholder can see, such as “Invite teammates to a team space”, that several slices of intent deliver.</Text>
                <Button variant="primary" size="sm" onClick={() => setAddEpic(true)}>
                  Add the first epic
                </Button>
              </div>
            )}
            {view === "all" && orphans.length ? (
              <section aria-labelledby="orphans-title" className="flex flex-col gap-3">
                <Heading level={3} size="title-2" id="orphans-title">
                  Slices whose epic is not in your workspace
                </Heading>
                <SliceList slices={orphans} status={status} />
              </section>
            ) : null}
          </section>
        </div>
        </SharingContext.Provider>
      </OnePane>

      <NewSliceDialog open={newSlice !== null} onOpenChange={(open) => !open && setNewSlice(null)} epics={status.epics} epicId={newSlice?.epicId} start={newSlice?.start} />
      <RenumberDialog id={renumber} onOpenChange={(open) => !open && setRenumber(null)} />
      <EpicSheet state={addEpic ? { mode: "add" } : null} onClose={() => setAddEpic(false)} />
      <ShareDialog scope={share} onClose={() => setShare(null)} />
      <PlaceholdersDialog open={placeholders} onOpenChange={setPlaceholders} />
      <AnswerQuestionDialog
        sliceId={answer}
        open={answer !== null}
        onOpenChange={(open) => !open && setAnswer(null)}
        error={answerError}
        setError={setAnswerError}
        onReopened={() => answer && void navigate(`/slices/${answer}/interview`, { state: { answer: true } })}
      />
    </WorkScreen>
  );
}

function RowLink({ to, state, children }: { to: string; state?: unknown; children: ReactNode }) {
  return (
    <li>
      <Link to={to} state={state} className="rounded-xs font-semibold text-accent-ink underline-offset-2 hover:underline">
        {children}
      </Link>
    </li>
  );
}

/** The engine's first recommended step, in its own words, with the one button that does it. */
function CarryOn({ action, onGo }: { action: NextAction; onGo: () => void }) {
  const route = routeFor(action);
  return (
    <section aria-labelledby="carry-on-title" className="flex flex-wrap items-center justify-between gap-x-8 gap-y-4 rounded-md border border-line bg-surface px-6 py-5">
      <div className="flex min-w-0 max-w-reading flex-col gap-1">
        <Text as="p" size="caption" tone="subtle">
          Carry on
        </Text>
        <Heading level={2} size="title-2" id="carry-on-title">
          {action.title}
        </Heading>
        {action.reason ? <Text tone="muted">{action.reason}</Text> : null}
      </div>
      <Button variant="primary" size="lg" onClick={onGo}>
        {route.label}
        {route.type === "navigate" ? <ArrowRight aria-hidden="true" /> : null}
      </Button>
    </section>
  );
}

/**
 * 0.53.0: what is only on this computer, in MACH's one sentence, and the act that shares it. Calm: a line, not a notice;
 * nothing here stops other work.
 */
function ShareLine({ note, onShare }: { note: string; onShare: () => void }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <p className="flex min-w-0 max-w-reading items-start gap-2 text-body text-ink-muted">
        <Share2 aria-hidden="true" className="mt-1 size-4 shrink-0 text-ink-subtle" />
        <span className="min-w-0">{note}</span>
      </p>
      <Button variant="primary" size="sm" onClick={onShare}>
        {SHARE_LABEL}
      </Button>
    </div>
  );
}

/** All slices, or only the ones assigned to the person (MACH's `status` with mine). A radio group, as the theme switch. */
function WhichSlices({ value, onChange }: { value: "all" | "mine"; onChange: (value: "all" | "mine") => void }) {
  const name = useId();
  const options = [
    { value: "all" as const, label: "All" },
    { value: "mine" as const, label: "Mine" },
  ];
  return (
    <fieldset className="ml-auto flex rounded-sm border border-line bg-surface-sunken p-0.5">
      <legend className="sr-only">Which slices to show</legend>
      {options.map((option) => (
        <label
          key={option.value}
          className={cn(
            "relative flex h-7 cursor-pointer items-center rounded-xs px-3 text-body-sm text-ink-muted hover:text-ink",
            "has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-1 has-[:focus-visible]:outline-focus",
            value === option.value && "bg-surface font-semibold text-ink shadow-1",
          )}
        >
          <input type="radio" name={name} value={option.value} checked={value === option.value} onChange={() => onChange(option.value)} className="sr-only" />
          {option.label}
        </label>
      ))}
    </fieldset>
  );
}

/** Only the slices assigned to the person, under their epics, with MACH's sentence saying whose and how many. */
function MineView({ status, mine }: { status: Status; mine: ReturnType<typeof useOperation<"status">> }) {
  if (!mine.data) {
    if (mine.error) {
      const { title, message } = describeError(mine.error);
      return (
        <Banner tone="danger" live="assertive" title={title} actions={<Button size="sm" onClick={mine.reload}>Try again</Button>}>
          {message}
        </Banner>
      );
    }
    return (
      <div role="status" aria-busy="true" aria-label="Reading the slices assigned to you" className="flex flex-col gap-3">
        <Skeleton className="h-5 w-72" />
        <Skeleton className="h-14 w-full" />
      </div>
    );
  }
  const groups = mineByEpic(status, mine.data);
  return (
    <div className="flex flex-col gap-6" aria-live="polite">
      {mine.data.mine?.note ? (
        <Text tone="muted" className="max-w-reading">
          {mine.data.mine.note}
        </Text>
      ) : null}
      {groups.map(({ epic, slices }) => (
        <section key={epic.epic_id} aria-labelledby={`mine-${epic.epic_id}`} className="flex flex-col gap-3 border-t border-line pt-6">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Heading level={3} size="title-2" id={`mine-${epic.epic_id}`}>
              {epic.title}
            </Heading>
            <ArtifactId>{epic.epic_id}</ArtifactId>
          </div>
          <SliceList slices={slices} status={status} />
        </section>
      ))}
    </div>
  );
}

/** Everything the engine reports as waiting for the PM, in one notice, plus problems reaching GitHub. */
function Notices({ status, refresh, refreshError, onRetry }: { status: Status; refresh: Refresh | null; refreshError: string | null; onRetry: () => void }) {
  const notices: ReactNode[] = [<ProjectStartNotice key="start" />, <ImportUnfinishedNotice key="import" status={status} />];
  if (refreshError) {
    notices.push(
      <Banner key="host" tone="danger" live="assertive" title="Could not check GitHub" actions={<Button size="sm" onClick={onRetry}>Try again</Button>}>
        {refreshError}
      </Banner>,
    );
  } else if (refresh?.github.problem) {
    notices.push(
      <Banner key="offline" tone="warning" live="polite" title="GitHub could not be read" actions={<Button size="sm" onClick={onRetry}>Try again</Button>}>
        {refresh.github.problem} Your drafts are safe and you can keep working; what is shown is from the last time GitHub was read.
      </Banner>,
    );
  }

  const waiting: ReactNode[] = [];
  const named = (slice: Status["slices"][number]) => <span className="font-semibold">{slice.title}</span>;
  for (const slice of status.slices) {
    if (pillsGithub(slice.github).changed_on_github)
      waiting.push(
        <li key={`c-${slice.slice_id}`}>
          {named(slice)} was changed on GitHub after {approverWords(slice.github)} approved it: the builders will not take it until it is marked ready again.
        </li>,
      );
    if (slice.github.newer_elsewhere)
      waiting.push(<li key={`n-${slice.slice_id}`}>Someone else saved a newer version of {named(slice)}: look at the two, then take theirs, or keep yours as a new version.</li>);
    if (slice.github.number_taken) waiting.push(<li key={`t-${slice.slice_id}`}>{named(slice)} {numberTakenLine(slice.github)}</li>);
    if (slice.github.unfinished) waiting.push(<li key={`u-${slice.slice_id}`}>Saving {named(slice)} to GitHub stopped part way: mark it ready again to finish.</li>);
    if (slice.github.state_label === "mach:question") waiting.push(<li key={`b-${slice.slice_id}`}>The builders have a question about {named(slice)}.</li>);
  }
  for (const w of status.approvals_withdrawn) {
    waiting.push(
      <li key={`w-${w.artifact}`}>
        Your approval of <span className="font-semibold">{titled(w.artifact, status)}</span> no longer holds{w.reason ? `: ${w.reason}` : "."}
        {w.at ? <span className="text-ink-muted"> ({formatWhen(w.at)})</span> : null}
      </li>,
    );
  }
  for (const slice of status.slices.filter((s) => s.open_questions > 0)) {
    waiting.push(
      <li key={`q-${slice.slice_id}`}>
        {named(slice)} has {plural(slice.open_questions, "open question")}.
      </li>,
    );
  }
  if (waiting.length) {
    notices.push(
      <Banner
        key="waiting"
        tone="warning"
        title={waiting.length === 1 ? "Something needs your answer" : `${waiting.length} things need your answer`}
        actions={
          <Button size="sm" asChild>
            <Link to="/inbox">Answer them</Link>
          </Button>
        }
      >
        <ul className="flex flex-col gap-1">{waiting}</ul>
      </Banner>,
    );
  }
  // M20: other product managers on the same repository. Calm and informational: nothing here stops other work, and
  // the one act a closed slice needs is already in the list above and under "Carry on".
  const team = teamNotices(status, refresh);
  if (team.length) {
    notices.push(
      <Banner key="team" tone="info" live="polite" title={team.length === 1 ? "From other product managers on GitHub" : `${team.length} things from other product managers on GitHub`}>
        <ul className="flex flex-col gap-1">
          {team.map((notice) => (
            <li key={notice.key}>
              <IssueText text={notice.text} urls={notice.urls} />
              {notice.close.length ? (
                <div className="mt-2">
                  <CloseProjectIssues numbers={notice.close} />
                </div>
              ) : null}
              {notice.link ? (
                <>
                  {" "}
                  <span className="whitespace-nowrap text-ink-muted">
                    (issue <IssueLink number={notice.link.number} url={notice.link.url} />)
                  </span>
                </>
              ) : null}
            </li>
          ))}
        </ul>
      </Banner>,
    );
  }
  if (status.github_updates_note || status.github_updates_not_made_note) {
    notices.push(
      <Banner key="updates" tone="info" title="Updates to GitHub">
        {[status.github_updates_note, status.github_updates_not_made_note].filter(Boolean).join(" ")}
      </Banner>,
    );
  }

  if (status.structural_errors.length) {
    // The engine's message names files; the PM sees the items they belong to, the exact words behind a disclosure.
    const affected = [...new Set(status.structural_errors.map((error) => describePath(error.split(":")[0] ?? error, status).label))];
    notices.push(
      <Banner key="structure" tone="danger" title="Some of your drafts no longer fit together">
        <p>
          {affected.length === 1 ? "Look at " : "Look at these: "}
          {affected.join("; ")}.
        </p>
        <Disclosure summary="What the check reported" className="mt-2 bg-transparent">
          <ul className="flex flex-col gap-1">
            {status.structural_errors.map((error) => (
              <li key={error} className="break-words font-mono text-caption text-ink-muted">
                {error}
              </li>
            ))}
          </ul>
        </Disclosure>
      </Banner>,
    );
  }
  return <div className="flex flex-col gap-3 empty:hidden">{notices}</div>;
}

/** "Invite a teammate (SLICE-001)" for an engine ID. */
function titled(id: string, status: Status): string {
  const title = titleFor(status, id);
  return title ? `${title} (${id})` : id;
}

function EpicBlock({ epic, status, onAddSlice }: { epic: StatusEpicRow; status: Status; onAddSlice: (start?: StartAs) => void }) {
  const slices = status.slices.filter((s) => s.epic_id === epic.epic_id);
  const sharing = epicSharing(epic, status);
  const { openShare } = useContext(SharingContext);
  const headingId = `epic-${epic.epic_id}-title`;
  const counts = epic.counts;
  const order = status.order.find((o) => o.epic_id === epic.epic_id);
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-3 border-t border-line pt-6">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <Heading level={3} size="title-2" id={headingId}>
          {epic.title}
        </Heading>
        <ArtifactId>{epic.epic_id}</ArtifactId>
        <EpicStatusPill status={epic.status} size="sm" />
        {epic.issue ? <IssueNumber number={epic.issue} url={epic.url} /> : null}
        {counts.total ? (
          <Text as="span" size="body-sm" tone="muted">
            {counts.ready_or_further} of {plural(counts.total, "slice")} ready or further
            <span className="sr-only"> ({counts.ready_or_further_means})</span>
          </Text>
        ) : null}
        {sharing.label ? (
          <Text as="span" size="body-sm" tone="muted">
            {sharing.label}
          </Text>
        ) : null}
      </div>
      {sharing.assigned.length ? (
        <Text size="caption" tone="muted">
          Assigned to {assignedWords(sharing.assigned)}
        </Text>
      ) : null}
      {counts.total ? (
        <Text size="caption" tone="subtle">
          Ready or further means {counts.ready_or_further_means}.
        </Text>
      ) : null}
      <ScopeNotes notes={scopeNotesOf(epic)} />
      <ScopeFacts epic={epic} />
      {/* M20: this epic's number was taken at the same moment by someone else's epic: said on the epic itself, with its one act. */}
      <EpicNumberTakenNotice epicId={epic.epic_id} moment={epic.same_moment} className="max-w-reading" />
      <div className="flex flex-wrap items-start gap-x-6 gap-y-2">
        <Link to={`/epics/${epic.epic_id}/today`} className="min-h-6 rounded-xs text-body-sm font-semibold text-accent-ink underline-offset-2 hover:underline">
          How {epic.title} works today
        </Link>
        {epic.acceptance_criteria?.length ? (
          <Fold label={doneWhenLabel(epic.acceptance_criteria.length)} className="max-w-reading">
            <ul className="flex list-disc flex-col gap-0.5 pl-5 text-body-sm text-ink-muted">
              {epic.acceptance_criteria.map((c) => (
                <li key={c}>{c}</li>
              ))}
            </ul>
          </Fold>
        ) : null}
      </div>
      {order?.slices.length ? (
        <OrderedSlices order={order} status={status} />
      ) : slices.length ? (
        <SliceList slices={slices} status={status} />
      ) : (
        <Text size="body-sm" tone="muted">
          No slices yet.
        </Text>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm" onClick={() => onAddSlice()}>
          <Plus aria-hidden="true" />
          Add a slice to {epic.title}
        </Button>
        <Button variant="ghost" size="sm" onClick={() => onAddSlice("small")}>
          <Feather aria-hidden="true" />
          Start a small change in {epic.title}
        </Button>
        {epic.status === "open" ? <SplitEpicDialog epic={epic} status={status} /> : null}
        {sharing.offerShare ? (
          <Button variant="ghost" size="sm" onClick={() => openShare({ kind: "epic", epicId: epic.epic_id, title: epic.title })}>
            <Share2 aria-hidden="true" />
            {SHARE_EPIC_LABEL}
          </Button>
        ) : null}
      </div>
    </section>
  );
}

/**
 * Ideas someone else published on GitHub, listed to read: each brief is their words, shown as data. What an idea lacks here
 * (its exploring, case and verdict stay on the computer where it was written) is said once, in the engine's words.
 */
function IdeasOnGithub({ status }: { status: Status }) {
  const found = status.ideas_on_github;
  if (!found?.items.length) return null;
  return (
    <Fold label={`${plural(found.items.length, "idea")} published on GitHub`} heading={2} boxed>
      <div className="flex flex-col gap-3">
        <Text size="body-sm" tone="muted" className="max-w-reading">
          {found.lacks}
        </Text>
        <ul className="flex flex-col gap-3">
          {found.items.map((idea) => (
            <li key={`${idea.idea_id}-${idea.issue}`} className="flex flex-col gap-1">
              <span className="flex flex-wrap items-baseline gap-x-2.5 gap-y-1">
                <span className="break-words text-body font-semibold text-ink">{idea.title ?? idea.idea_id}</span>
                <ArtifactId>{idea.idea_id}</ArtifactId>
                <IssueLink number={idea.issue} url={idea.url} />
              </span>
              {idea.brief ? <p className="max-w-reading whitespace-pre-wrap break-words text-body-sm text-ink-muted">{idea.brief}</p> : null}
            </li>
          ))}
        </ul>
      </div>
    </Fold>
  );
}

/** Each slice with the engine's state for it, when it got there, and the way into its interview or its specification. */
function SliceList({ slices, status }: { slices: Status["slices"]; status: Status }) {
  return (
    <ul className="flex flex-col divide-y divide-line rounded-md border border-line bg-surface">
      {slices.map((slice) => (
        <SliceRow key={slice.slice_id} slice={slice} status={status} />
      ))}
    </ul>
  );
}

function SliceRow({ slice, status, children }: { slice: StatusSliceRow; status: Status; children?: ReactNode }) {
  const current = slice.slice_id === status.current_slice;
  const { refresh, me, openShare } = useContext(SharingContext);
  const sharing = sliceSharing(slice, { me, refresh });
  const interview = slice.editable === false ? null : slice.status === "draft" ? "Start the interview" : slice.status === "interviewing" ? "Continue the interview" : null;
  return (
    <li className={cn("flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-3", current && "bg-accent-soft")}>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-2.5 gap-y-1">
          <Link to={`/slices/${slice.slice_id}`} className="rounded-xs text-body font-semibold text-ink underline-offset-2 hover:underline">
            {slice.title}
          </Link>
          <ArtifactId>{slice.slice_id}</ArtifactId>
          <SmallChangeLabel slice={slice} className="self-center" />
        </span>
        {slice.open_questions > 0 || current || slice.github.approved_by || sharing.assigned ? (
          <span className="text-caption text-ink-muted">
            {[
              current ? "You were last working on this slice" : null,
              slice.open_questions > 0 ? `${plural(slice.open_questions, "open question")}` : null,
              slice.github.approved_by ? `Approved by @${slice.github.approved_by}` : null,
              sharing.assigned,
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
        ) : null}
        <SliceTimes github={slice.github} mode="latest" />
        <SharingNotes notes={sharing.notes} className="pt-0.5" />
      </div>
      <SliceStatusPill status={slice.status} size="sm" />
      <SharedPills pills={sharing.pills} />
      <SliceGithubPills github={pillsGithub(slice.github)} size="sm" />
      {slice.github.issue ? <IssueLink number={slice.github.issue} url={slice.github.url} /> : null}
      {interview ? (
        <Button size="sm" variant={current ? "secondary" : "ghost"} asChild>
          <Link to={`/slices/${slice.slice_id}/interview`} aria-label={`${interview}: ${slice.title}`}>
            {interview}
          </Link>
        </Button>
      ) : null}
      {children}
      <SliceMenu slice={slice} menu={sharing.menu} onShare={openShare} />
    </li>
  );
}

/**
 * An epic's slices in the engine's order (`status.order`), each with Move up and Move down. Moving
 * is reversible, so it is not confirmed; the engine's note is announced politely. A slice GitHub
 * lists under the epic that is not in this workspace keeps its place and leads to "On GitHub".
 */
function OrderedSlices({ order, status }: { order: OrderRow; status: Status }) {
  const [moving, setMoving] = useState<string | null>(null);
  const [said, setSaid] = useState("");
  const move = async (key: string, args: OperationArgs<"slice.move">) => {
    setMoving(key);
    try {
      const result = await client.op("slice.move", args);
      setSaid(result.note);
    } catch (cause) {
      const { title, message } = failureText(toApiError(cause, "slice.move"), `${args.slice_id} was not moved`);
      setSaid(`${title}. ${message}`);
      toast({ tone: "danger", title, description: message });
    } finally {
      setMoving(null);
    }
  };
  const items = order.slices;
  const first = items[0];
  return (
    <div className="flex flex-col gap-2">
      <ul className="flex flex-col divide-y divide-line rounded-md border border-line bg-surface">
        {items.map((item, index) => {
          const row = item.in_workspace ? status.slices.find((s) => s.slice_id === item.slice_id) : undefined;
          const title = row?.title ?? item.title ?? item.slice_id;
          const buttons = (
            <span className="flex items-center gap-1">
              <Button
                size="sm"
                variant="ghost"
                aria-label={`Move ${title} up`}
                disabled={index === 0 || moving !== null}
                loading={moving === `${item.slice_id}-up`}
                onClick={() => void move(`${item.slice_id}-up`, { slice_id: item.slice_id, before: items[index - 1]!.slice_id })}
              >
                <ArrowUp aria-hidden="true" />
              </Button>
              <Button
                size="sm"
                variant="ghost"
                aria-label={`Move ${title} down`}
                disabled={index === items.length - 1 || moving !== null}
                loading={moving === `${item.slice_id}-down`}
                onClick={() => void move(`${item.slice_id}-down`, { slice_id: item.slice_id, after: items[index + 1]!.slice_id })}
              >
                <ArrowDown aria-hidden="true" />
              </Button>
            </span>
          );
          if (row) {
            return (
              <SliceRow key={item.slice_id} slice={row} status={status}>
                {buttons}
              </SliceRow>
            );
          }
          return (
            <li key={item.slice_id} className="flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-3">
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="flex min-w-0 flex-wrap items-baseline gap-x-2.5 gap-y-1">
                  <span className="min-w-0 break-words text-body text-ink">{title}</span>
                  <ArtifactId>{item.slice_id}</ArtifactId>
                </span>
                <span className="text-caption text-ink-muted">
                  Saved on GitHub by someone else; not in your workspace. Its title is as written on GitHub.{" "}
                  <Link to="/github" className="font-semibold text-accent-ink underline-offset-2 hover:underline">
                    See it on GitHub's list<span className="sr-only">: {item.slice_id}</span>
                  </Link>
                </span>
              </div>
              {item.state_label ? <Text as="span" size="body-sm" tone="muted">{builderStates[item.state_label].label}</Text> : null}
              {item.issue ? <IssueNumber number={item.issue} url={null} /> : null}
              {buttons}
            </li>
          );
        })}
      </ul>
      {order.note ? (
        <div className="flex flex-wrap items-center gap-3">
          <Text size="body-sm" tone={order.unfinished ? "warning" : "muted"}>
            {order.note}
          </Text>
          {order.unfinished && first ? (
            <Button size="sm" loading={moving === "finish"} disabled={moving !== null} onClick={() => void move("finish", { slice_id: first.slice_id, first: true })}>
              Finish the move
            </Button>
          ) : null}
        </div>
      ) : null}
      <p role="status" aria-live="polite" className="sr-only">
        {said}
      </p>
    </div>
  );
}

function HomeSkeleton() {
  return (
    <Page width="reading">
      <div role="status" aria-busy="true" aria-label="Reading your project" className="flex flex-col gap-10">
        <div className="flex flex-col gap-4">
          <Skeleton className="h-11 w-80" />
          <SkeletonText lines={2} />
          <Skeleton className="h-4 w-96" />
        </div>
        <Skeleton className="h-24 w-full" />
        <div className="flex flex-col gap-4">
          <Skeleton className="h-7 w-56" />
          <Skeleton className="h-14 w-full" />
          <Skeleton className="h-14 w-full" />
        </div>
      </div>
    </Page>
  );
}
