export const meta = {
  name: 'belt',
  description: 'Run MACH tickets through the factory unattended: build, verify and review each in its own cell, several at once as the schedule allows',
  whenToUse: 'Several groomed MACH tickets should move through build, verification and review without a person driving each one. Pass the ticket IDs as args, e.g. ["LOCAL-001", "LOCAL-002"], or {"tickets": ["LOCAL-001", "LOCAL-002"], "until": "merge", "limit": 2, "sequential": false, "by_person": false}. mach schedule decides which may run together. Stops each ticket wherever a person is needed.',
  phases: [
    { title: 'Preflight', detail: 'read the status, refresh the readiness audit once' },
    { title: 'Groom', detail: 'headless grooming for tickets that need it' },
    { title: 'Build', detail: 'one builder per ticket, in its own cell' },
    { title: 'Verify', detail: 'a fresh verifier per build' },
    { title: 'Review', detail: 'a fresh panel per verified ticket' },
    { title: 'Wrap up', detail: 'merge approved tickets where the settings allow, then clean up' },
    { title: 'Learn', detail: 'an observe pass when one is due, then its tuning ticket' },
  ],
}

// The order of work is decided by mach, MACH's program, never here: this script only asks "what next?",
// starts the worker it names, and asks again. Workflow scripts cannot run commands themselves,
// so a relay agent ("clerk") runs mach. The program's path comes in the arguments (mach schedule and pull
// print it in workflow_args), and every relay is given the exact command, so no relay has to find or load anything.
// Only when the arguments do not carry it does one agent ask the program first (mach where). A supervised execution is
// always given it (the Factory's executor writes it into the run's arguments): its tool rules allow the program only by
// its absolute path, so that relative lookup would be refused there.

const options = !Array.isArray(args) && args && typeof args === 'object' ? args : {}
const tickets = [...new Set((Array.isArray(args) ? args : options.tickets || []).map(value => String(value).trim()).filter(Boolean))]
// Optional: stop each ticket before this station (for example "merge"), leaving it for a person.
const until = typeof options.until === 'string' ? options.until : ''
// Optional: how many at once. The schedule clamps a limit above the settings unless a person raised it for this run.
const limit = Number.isInteger(options.limit) && options.limit >= 1 ? options.limit : 0
const sequential = options.sequential === true
const byPerson = options.by_person === true && limit > 0
// A person named these tickets (mach schedule --named put it in workflow_args): each ticket's first `next` says so (--by-person),
// so work another worker has is taken over once, with a warning. Later calls are routine and take nothing over.
const named = options.named === true
// The person's word is passed once per ticket per run: a ticket taken over by someone else later in this run is stopped and
// reported, never taken back without a person naming it again.
const namedOnce = new Set()
if (!tickets.length) {
  return { error: 'Pass the ticket IDs to run, for example ["LOCAL-001", "LOCAL-002"].' }
}
const USABLE_ID = /^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$/
const MAX_AT_ONCE = 8 // the belt's own fixed maximum, whatever a relay reports

const MAX_STEPS = 19 // three judging rounds need at most 11 steps, and a review notes pass three more; this is a backstop
const PHASE = { audit: 'Preflight', groom: 'Groom', plan: 'Groom', build: 'Build', 'build-lanes': 'Build', revise: 'Build', 'resolve-main': 'Build', verify: 'Verify', review: 'Review', merge: 'Wrap up', cleanup: 'Wrap up' }
const text = { type: 'string' }
// The fixed set of steps mach names and of workers the factory ships, by both their names: mach-builder in a project
// install (a person's run), and the same name with a colon for the dash in the plugin a supervised execution loads,
// where mach names them so.
const ACTIONS = ['audit', 'groom', 'plan', 'build', 'build-lanes', 'revise', 'resolve-main', 'verify', 'review', 'merge', 'cleanup', 'stop', 'ERROR']
const AGENT_TYPES = ['builder', 'contract-engineer', 'verifier', 'reviewer'].flatMap(name => [`mach-${name}`, `mach:${name}`])
const STEP = {
  type: 'object',
  properties: {
    action: { type: 'string', enum: ACTIONS }, stop: { type: 'boolean' }, reason: text, stage: text, needs: text,
    agent_type: { type: 'string', enum: ['', ...AGENT_TYPES], description: 'the "agent_type" field exactly, or an empty string when it is null or absent' },
    model: text, prompt: text,
    warnings: { type: 'array', items: text, description: 'the "warnings" list exactly (what was taken over, said first), or an empty list' },
    seats: {
      type: 'array', description: 'the "seats" list exactly, or an empty list when it is absent',
      items: { type: 'object', properties: { role: text, model: text, agent_type: text, prompt: text }, required: ['role', 'model', 'agent_type', 'prompt'] },
    },
    seat_refused: text,
  },
  required: ['action', 'stop', 'reason', 'agent_type'],
}

// BEGIN cleanStep: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// A relay copies mach's step, and a model's copy is not trusted: a blank, whitespace-only or quote-only value is
// absent, an agent type outside AGENT_TYPES falls back to the default worker with a note, and a step that names no
// known action, or work with no prompt, is refused so that no agent is started with empty fields. Review and build-lanes
// have no prompt: their workers' prompts come from review-start and lanes-start.
function cleanStep(step, agentTypes) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  if (!step || typeof step !== 'object') return { error: 'mach next returned nothing usable' }
  const action = clean(step.action)
  if (!action || action === 'ERROR') return { error: clean(step.reason) || 'mach next failed' }
  if (!['audit', 'groom', 'plan', 'build', 'build-lanes', 'revise', 'resolve-main', 'verify', 'review', 'merge', 'cleanup', 'stop'].includes(action)) {
    return { error: `mach next named an unknown step '${action.slice(0, 40)}'` }
  }
  const out = { action, stop: step.stop === true || action === 'stop', reason: clean(step.reason), stage: clean(step.stage), needs: clean(step.needs),
    agent_type: clean(step.agent_type), model: clean(step.model), prompt: typeof step.prompt === 'string' ? step.prompt.trim() : '' }
  let note = ''
  if (out.agent_type && !agentTypes.includes(out.agent_type)) {
    note = `unknown agent type '${out.agent_type.slice(0, 40)}' ignored; the default worker runs this step`
    out.agent_type = ''
  }
  if (!out.stop && out.action !== 'review' && out.action !== 'build-lanes' && !out.prompt) return { error: `mach next gave the ${action} step no prompt` }
  return { step: out, note }
}
// END cleanStep
// BEGIN cleanSeats: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// A relay copies the panel's seats, and a model's copy is not trusted: a seat is only ever a reviewer, so a seat whose
// agent type is absent, or is anything but the reviewer's two names, runs as the reviewer this install has. A seat with
// no prompt is left out.
function cleanSeats(seats, reviewer) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  const out = []
  const notes = []
  for (const seat of Array.isArray(seats) ? seats : []) {
    if (!seat || typeof seat.prompt !== 'string' || !seat.prompt.trim()) continue
    let agentType = clean(seat.agent_type)
    if (agentType.replace(':', '-') !== 'mach-reviewer') {
      if (agentType) notes.push(`the ${clean(seat.role) || 'review'} seat named the agent type '${agentType.slice(0, 40)}', which is not the reviewer; it runs as ${reviewer}`)
      agentType = reviewer
    }
    out.push({ role: clean(seat.role) || 'review', model: clean(seat.model), agent_type: agentType, prompt: seat.prompt })
  }
  return { seats: out, notes }
}
// END cleanSeats
// BEGIN cleanSchedule: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// A relay copies mach schedule's answer, and a model's copy is not trusted. Only tickets still pending are started,
// each once; running never exceeds the ceiling the relay read, nor `most`; an unreadable ceiling counts as 1. A ticket
// to be prepared stops before build; an "until" that is neither empty nor "build" stops it there too (fewer, never more).
function cleanSchedule(plan, pending, running, most) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  if (!plan || typeof plan !== 'object') return { error: 'mach schedule returned nothing usable', start: [], held: [] }
  // A refusal is an object ({code, message, next}); its message is what is said.
  const refused = plan.refused && typeof plan.refused === 'object' ? clean(plan.refused.message) || clean(plan.refused.code) || 'mach schedule refused' : clean(plan.refused)
  if (refused) return { error: refused, start: [], held: [] }
  const read = typeof plan.in_force === 'string' ? Number(clean(plan.in_force)) : plan.in_force
  const ceiling = Math.min(Number.isInteger(read) && read >= 1 ? read : 1, most)
  const busy = running.map(String)
  const room = Math.max(0, ceiling - busy.length)
  const key = item => (item && typeof item === 'object' ? clean(item.given) || clean(item.ticket_id) : '')
  const start = []
  const taken = new Set()
  for (const item of Array.isArray(plan.start) ? plan.start : []) {
    const ticket = key(item)
    if (!ticket || !pending.includes(ticket) || busy.includes(ticket) || taken.has(ticket)) continue
    if (start.length >= room) break
    taken.add(ticket)
    const asked = clean(item.until).toLowerCase()
    start.push({ ticket, until: ['', 'null', 'none'].includes(asked) ? '' : 'build' })
  }
  const held = []
  for (const item of Array.isArray(plan.held) ? plan.held : []) {
    const ticket = key(item)
    if (!ticket || !pending.includes(ticket) || taken.has(ticket)) continue
    taken.add(ticket)
    const after = (Array.isArray(item.after) ? item.after : []).map(clean).filter(Boolean).slice(0, 10)
    held.push({ ticket, why: clean(item.why).slice(0, 400) || 'the schedule held it', after })
  }
  return { start, held, ceiling }
}
// END cleanSchedule
// BEGIN cleanHolder: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// The holder token the first relay copied from mach where. A model's copy is not trusted: only lowercase hex of a
// bounded length is used; anything else counts as no holder, and the run then claims nothing.
function cleanHolder(value) {
  const read = typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : ''
  return /^[0-9a-f]{8,64}$/.test(read) ? read : ''
}
// END cleanHolder
// BEGIN cleanPlace: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// Where MACH's program is, from the workflow's arguments (mach schedule and pull print them in workflow_args: project,
// mach, holder). They reach a command line, so they are used only when each is a plain absolute path with nothing a shell
// reads, and the program's is a file named mach: otherwise the answer is null and one agent asks the program, as before.
function cleanPlace(given) {
  if (!given || typeof given !== 'object') return null
  const plain = value => typeof value === 'string' && /^\/[A-Za-z0-9 _.,@+=:~\/-]{1,1000}$/.test(value) && !/\/\.\.?(\/|$)/.test(value)
  if (!plain(given.mach) || !/\/mach$/.test(given.mach) || !plain(given.project)) return null
  return { mach: given.mach, project: given.project.replace(/\/+$/, '') || '/', holder: typeof given.holder === 'string' ? given.holder : '' }
}
// END cleanPlace
// BEGIN cleanLanes: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// A relay copies mach lanes-start's answer, and a model's copy is not trusted. The whole answer is refused, and no builder
// is started, when it names a status or a next command this line does not know, lanes with any status but OPEN, an OPEN
// with no lane or with more lanes than `most`, a lane twice or by an unusable name, an agent type that is not the builder,
// an empty prompt, a workdir that is not exactly <project>/.factory/worktrees/<ticket>/lanes/<lane>/repo for this run's own
// project folder (`projects`: the folder the run started in, and the one mach where reported for it, which may be the same
// folder with its links resolved), or a prompt that is not exactly the build station's own words for this ticket, lane, workdir
// and holder (the build station's lane prompt, apps/mach/internal/station/build/lanework lanePrompt): a prompt that merely
// mentions the folder, or adds anything to those words, is refused.
function cleanLanes(answer, most, ticket, projects, holder) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  if (!answer || typeof answer !== 'object') return { error: 'mach lanes-start returned nothing usable' }
  const status = clean(answer.status).toUpperCase()
  const reason = clean(answer.reason).slice(0, 600)
  if (!status || status === 'ERROR') return { error: reason || 'mach lanes-start failed' }
  if (!['OPEN', 'SEQUENTIAL', 'NONE_LEFT', 'WAIT', 'REFUSED'].includes(status)) return { error: `mach lanes-start answered an unknown status '${status.slice(0, 40)}'` }
  const then = clean(answer.then)
  if (!['lanes-start', 'lanes-join', 'next', 'wait', 'person'].includes(then)) return { error: `mach lanes-start named an unknown next command '${then.slice(0, 40)}'` }
  const out = { status, then, reason, needs: clean(answer.needs).slice(0, 60), next: clean(answer.next).slice(0, 600), holder: clean(answer.holder), lanes: [] }
  const lanes = Array.isArray(answer.lanes) ? answer.lanes : []
  if (status !== 'OPEN') return lanes.length ? { error: `mach lanes-start listed lanes to start with the status ${status}` } : { answer: out }
  if (!lanes.length) return { error: 'mach lanes-start answered OPEN with no lane to start' }
  if (lanes.length > most) return { error: `mach lanes-start listed ${lanes.length} lanes, more than the ${most} this line starts at once` }
  const roots = (Array.isArray(projects) ? projects : []).map(clean).filter(root => root.startsWith('/') && !/\/\.\.?(\/|$)/.test(root))
    .map(root => root.replace(/\/+$/, ''))
  const owner = clean(holder)
  if (!roots.length) return { error: 'this run does not know its own project folder, so no lane can be checked' }
  if (!/^[A-Za-z0-9_-]{8,64}$/.test(owner)) return { error: 'this run has no usable holder for the lanes, so no lane prompt can be checked' }
  const seen = new Set()
  for (const item of lanes) {
    if (!item || typeof item !== 'object') return { error: 'mach lanes-start listed a lane that cannot be read' }
    const lane = clean(item.lane)
    if (!/^L[0-9]{1,3}$/.test(lane) || seen.has(lane)) return { error: `mach lanes-start listed an unusable or repeated lane '${lane.slice(0, 20)}'` }
    seen.add(lane)
    const agentType = clean(item.agent_type)
    if (agentType.replace(':', '-') !== 'mach-builder') return { error: `lane ${lane} names the agent type '${agentType.slice(0, 40)}', not the builder` }
    const workdir = clean(item.workdir)
    const home = clean(ticket) ? roots.find(root => workdir === `${root}/.factory/worktrees/${clean(ticket)}/lanes/${lane}/repo`) : undefined
    if (!home) {
      return { error: `lane ${lane}'s workdir is not its own folder in ${clean(ticket) || 'this ticket'}'s cell in this project` }
    }
    const prompt = typeof item.prompt === 'string' ? item.prompt.trim() : ''
    if (!prompt) return { error: `lane ${lane} has no prompt` }
    const t = clean(ticket)
    // The build station names the program by its full path in the project, written as one shell word.
    const shellWord = word => (/^[A-Za-z0-9_@%+=:,./-]+$/.test(word) ? word : `'${word.replace(/'/g, `'"'"'`)}'`)
    const expected = `Build lane ${lane} of MACH ticket ${t}. Follow the build skill's section 'Building one lane': run ` +
      `${shellWord(`${home}/.factory/bin/mach`)} build next ${t} --lane ${lane} --holder ${owner}, give the same --holder ${owner} to red, green, done and ` +
      `hand-back, work only in ${workdir}, and stop when it answers LANE_DONE.`
    if (prompt !== expected) return { error: `lane ${lane}'s prompt is not the build station's own prompt for that lane` }
    const done = Number.isInteger(item.done) && item.done >= 0 ? item.done : 0
    const tasks = (Array.isArray(item.tasks) ? item.tasks : []).map(clean).filter(Boolean).slice(0, 60)
    out.lanes.push({ lane, agent_type: agentType, model: clean(item.model), prompt, workdir, tasks, done })
  }
  return { answer: out }
}
// END cleanLanes
// BEGIN cleanJoin: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// The relay's copy of mach lanes-join's (or lanes-hand-back's) answer. An unknown status or next command is refused; what
// the station did is kept only as plain, bounded text, for the log and the ticket's result.
function cleanJoin(answer) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  if (!answer || typeof answer !== 'object') return { error: 'mach lanes-join returned nothing usable' }
  const status = clean(answer.status).toUpperCase()
  const reason = clean(answer.reason).slice(0, 600)
  if (!status || status === 'ERROR') return { error: reason || 'mach lanes-join failed' }
  if (!['JOINED', 'INTERACTION', 'HANDED_BACK', 'REFUSED', 'WAIT'].includes(status)) return { error: `mach lanes-join answered an unknown status '${status.slice(0, 40)}'` }
  const then = clean(answer.then)
  if (!['lanes-start', 'next', 'wait', 'person'].includes(then)) return { error: `mach lanes-join named an unknown next command '${then.slice(0, 40)}'` }
  if ((status === 'JOINED' || status === 'INTERACTION') && then !== 'next') return { error: `mach lanes-join answered ${status} but not to go on in the cell` }
  if (status === 'HANDED_BACK' && then !== 'lanes-start') return { error: 'mach lanes-hand-back answered HANDED_BACK but not to ask for the lanes again' }
  return { status, then, reason, needs: clean(answer.needs).slice(0, 60), next: clean(answer.next).slice(0, 600) }
}
// END cleanJoin
// BEGIN cleanPickUp: a pure function, evaluated on its own by the Go tests (apps/mach/internal/factory/belt, beltjs_test.go).
// A worker agent that answers null died on an API or network error after the runtime's own retries (or was skipped): that is all
// this script can see, and it is not about the work. `answer` is the relay's copy of mach interrupted's answer; `tries` this run's
// own count for the same step, this ending included. The step starts again only while both say so, never more than `most` times:
// { go, recorded, reason }. `recorded` says whether mach wrote the ending down (a null relay could not).
function cleanPickUp(answer, tries, most) {
  const clean = value => (typeof value === 'string' ? value.trim().replace(/^["'`\s]+|["'`\s]+$/g, '') : '')
  const said = answer && typeof answer === 'object' ? clean(answer.said).slice(0, 600) : ''
  if (!answer || typeof answer !== 'object') {
    return { go: false, recorded: false, reason: 'its agent ended without an answer, and the relay that records it could not be reached either: the API or the network is likely down. Nothing done so far is lost.' }
  }
  const stopped = answer.stopped === true || answer.retry === false
  if (stopped || !(Number.isInteger(tries) && tries >= 1 && tries <= most) || answer.retry !== true) {
    return { go: false, recorded: stopped, reason: said || `its agent ended without an answer ${Math.max(tries, 1)} times; nothing done so far is lost` }
  }
  return { go: true, recorded: true, reason: said || 'its agent ended without an answer; the same step starts again after a wait' }
}
// END cleanPickUp
const PICKUP_TRIES = 3 // mach's own limit too (mach interrupted): the same step is started again at most this many times
const MAX_WAIT_CALLS = 12 // each wait asks mach to wait at most 110 s; 15 minutes takes 9
const STATUS = {
  type: 'object',
  properties: {
    is_mach_project: { type: 'boolean' }, project: text,
    audit_state: text,
    observe_due: { type: 'boolean' },
    factory_tuning_ready: { type: 'array', items: { type: 'string' } },
  },
  required: ['is_mach_project', 'audit_state', 'observe_due', 'factory_tuning_ready'],
}
const PANEL = {
  type: 'object',
  properties: {
    refused: { type: 'object', description: 'the "refused" object exactly ({code, message, next}) when the command refused; absent otherwise',
      properties: { code: text, message: text, next: text } },
    seats: {
      type: 'array',
      items: { type: 'object', properties: { role: text, model: text, agent_type: text, prompt: text }, required: ['role', 'model', 'agent_type', 'prompt'] },
    },
  },
  required: ['seats'],
}
const TALLY = {
  type: 'object',
  properties: { outcome: { type: 'string', description: 'the "outcome" field, or "ERROR" if the command refused' }, detail: text },
  required: ['outcome'],
}

const LANES = {
  type: 'object',
  properties: {
    status: { type: 'string', description: 'the "status" field exactly (OPEN, SEQUENTIAL, NONE_LEFT, WAIT or REFUSED); "ERROR" only if the command refused or printed no JSON' },
    then: text, reason: text, needs: text, next: text, holder: text,
    lanes: {
      type: 'array',
      items: {
        type: 'object',
        properties: { lane: text, tasks: { type: 'array', items: text }, workdir: text, agent_type: text, model: text, prompt: text, done: { type: 'number' } },
        required: ['lane', 'workdir', 'agent_type', 'model', 'prompt'],
      },
    },
  },
  required: ['status', 'then', 'reason', 'lanes'],
}
const JOIN = {
  type: 'object',
  properties: {
    status: { type: 'string', description: 'the "status" field exactly (JOINED, INTERACTION, REFUSED or WAIT); "ERROR" only if the command refused or printed no JSON' },
    then: text, reason: text, needs: text, next: text,
  },
  required: ['status', 'then', 'reason'],
}

const SCHEDULE = {
  type: 'object',
  properties: {
    refused: { type: 'object', description: 'the "refused" object exactly ({code, message, next}) when the command refused; absent otherwise',
      properties: { code: text, message: text, next: text } },
    in_force: { type: 'number', description: 'the "in_force" field of the "ceiling" object' },
    start: {
      type: 'array',
      items: { type: 'object', properties: { ticket_id: text, given: text, until: text }, required: ['ticket_id', 'until'] },
    },
    held: {
      type: 'array',
      items: { type: 'object', properties: { ticket_id: text, given: text, why: text, after: { type: 'array', items: text } }, required: ['ticket_id', 'why'] },
    },
  },
  required: ['in_force', 'start', 'held'],
}

const PICKUP = {
  type: 'object',
  properties: { retry: { type: 'boolean' }, stopped: { type: 'boolean' }, said: text, wait_seconds: { type: 'number' } },
  required: ['retry', 'stopped', 'said'],
}
const WAITED = {
  type: 'object',
  properties: { ready: { type: 'boolean' }, seconds_left: { type: 'number' } },
  required: ['ready'],
}

// What `mach intent plan-scouts` reports to the belt: which parts of the plan a scout looks up, and which already have
// a note. Each scout reads its own instructions from the same command, so they are never copied through a clerk.
const SCOUTS = {
  type: 'object',
  properties: {
    wanted: { type: 'boolean' },
    units: { type: 'array', items: { type: 'object', properties: { unit: text, have: { type: 'boolean' } }, required: ['unit'] } },
  },
  required: ['wanted'],
}

// What `mach build tests` reports to the belt: the test tasks to write at the same time, and which are written already.
// Each writer reads its own instructions from the same command.
const TESTS = {
  type: 'object',
  properties: {
    status: text,
    units: { type: 'array', items: { type: 'object', properties: { task: text, written: { type: 'boolean' } }, required: ['task'] } },
  },
  required: ['status'],
}

const WHERE = {
  type: 'object',
  properties: { project: text, mach: text, holder: text },
  required: ['project', 'mach'],
}

phase('Preflight')
const where = cleanPlace(options) || cleanPlace(await agent(
  'Do these two things in order, and do not change directory at any point.\n' +
    '1. Run `pwd` as your very first command and note its output: that folder is the project. Report it as "project".\n' +
    '2. Ask MACH\'s program where it is: run exactly `.factory/bin/mach where --json` and nothing else.\n' +
    '   It prints a small JSON object; report its "mach" and "holder" fields exactly. Ignore its "project" field: use the folder from step 1.\n' +
    '   If the command cannot be run, report an empty "mach".',
  { label: 'locate mach', phase: 'Preflight', schema: WHERE, model: 'haiku', effort: 'low' },
))
if (!where) {
  return { error: "MACH's program could not be found, so nothing was started. Run the workflow from the project's own folder, where MACH is installed (.factory/bin/mach); if it is not there, install MACH with install.sh." }
}
// A word for the shell, written as mach writes it (proc.Quote): as it is when it holds only plain characters, else in
// single quotes. The program's path is written exactly so, because the Factory's consented tool rule for MACH is
// `Bash(<that same word> *)`: a path written another way is not allowed in a supervised execution.
const quote = word => (/^[A-Za-z0-9_@%+=:,./-]+$/.test(word) ? word : `'${word.replace(/'/g, `'"'"'`)}'`)
const MACH = quote(where.mach)
const PROJECT = quote(where.project)
// One holder for this whole run: every `next` claims its step for it, and `schedule` holds only tickets another
// worker has claimed. Without a usable one the run claims nothing, and mach still refuses a step another worker holds.
const HOLDER = cleanHolder(where.holder)
if (!HOLDER) log('This run was given no usable holder, so each step is claimed for a new holder only when another worker has it.')

async function scoutPlan(ticket) {
  await clerk(`intent plan-brief ${ticket}`, { type: 'object', properties: { path: text } }, `${ticket}: plan brief`, 'Groom')
  const laid = await clerk(`intent plan-scouts ${ticket}`, SCOUTS, `${ticket}: lay out scouts`, 'Groom')
  const units = laid && laid.wanted === true && Array.isArray(laid.units)
    ? laid.units.filter(item => item && /^U[0-9]{2}$/.test(String(item.unit || '')) && item.have !== true).map(item => String(item.unit))
    : []
  if (!units.length) return
  await parallel(units.map(unit => () =>
    agent(
      'You are one scout for a plan. First run exactly the one command in the code block below, complete and unchanged, and nothing else:\n\n' +
        '```bash\n' + `${MACH} intent plan-scouts ${ticket} --project ${PROJECT} --json` + '\n```\n\n' +
        `It prints JSON with a list "units". Find the one whose "unit" is "${unit}" and do exactly what its "prompt" says, and only that. ` +
        'Use the Read, Glob and Grep tools to look, and the Write tool for the one note it names. Run no other command and load no skill.',
      { label: `${ticket}: scout ${unit}`, phase: 'Groom', model: 'sonnet', effort: 'low' },
    )))
  await clerk(`intent plan-merge ${ticket}`, { type: 'object', properties: { ticket_id: text } }, `${ticket}: merge scouts' lines`, 'Groom')
}

async function testsAtOnce(ticket) {
  const handed = await clerk(`build tests ${ticket}`, TESTS, `${ticket}: hand out the tests`, 'Build')
  const tasks = handed && handed.status === 'TESTS' && Array.isArray(handed.units)
    ? handed.units.filter(item => item && /^T[0-9]{2,3}$/.test(String(item.task || '')) && item.written !== true).map(item => String(item.task))
    : []
  if (!tasks.length) return
  await parallel(tasks.map(task => () =>
    agent(
      'You write one test of a build. First run exactly the one command in the code block below, complete and unchanged, and nothing else:\n\n' +
        '```bash\n' + `${MACH} build tests ${ticket} --project ${PROJECT} --json` + '\n```\n\n' +
        `It prints JSON with a list "units". Find the one whose "task" is "${task}" and do exactly what its "prompt" says, and only that. ` +
        'Run no other MACH command, no git command, and load no skill.',
      { label: `${ticket}: test ${task}`, phase: 'Build', model: 'sonnet' },
    )))
}

// A worker that cannot start at all because this install has no agent of its type is a fault in the setup, not an ending
// to wait out: starting it again would fail the same way. `start` answers a NotStarted for it, and anything else as agent does.
class NotStarted { constructor(why) { this.why = why } }
const notInstalled = error => /agent type .*(not found|unknown|does not exist)|(unknown|no such) (sub)?agent type/i.test(String((error && error.message) || error || ''))
function start(prompt, opts) {
  return Promise.resolve().then(() => agent(prompt, opts)).catch(error => {
    if (notInstalled(error)) return new NotStarted(String((error && error.message) || error).slice(0, 300))
    throw error
  })
}
function setupFault(ticket, stage, what, notStarted, stations) {
  return { ticket, outcome: 'error', stage: stage || '', waiting_for: 'a person: MACH\'s agents are not all installed here',
    reason: `${what} could not start: ${notStarted.why}. This is the setup, not the work, and nothing done so far is lost. ` +
      'Run .factory/bin/mach upgrade in the project\'s own folder, restart Claude Code so it loads the agents, then run the ticket again.', stations }
}
// The reviewer as this install names it: with a colon once any step named a worker so (the plugin a supervised execution loads).
let REVIEWER = 'mach-reviewer'

function clerk(command, schema, label, phase) {
  return agent(
    'Run exactly the one command in the code block below, complete and unchanged, including its last words, and nothing else:\n\n' +
      '```bash\n' + `${MACH} ${command}${HOLDER && /^(next|schedule|review-start|review-tally|lanes-start|lanes-join|lanes-hand-back) /.test(command) ? ' --holder ' + HOLDER : ''} --project ${PROJECT} --json` + '\n```\n\n' +
      'Report the fields of the JSON it prints, copied exactly; use an empty string where a field is null or absent. ' +
      'If the JSON has a "refused" object, the command refused: copy that object as "refused" where the report has that field, set "action" (or "outcome", or "status") to "ERROR", set any true/false field to false, and put the refusal\'s "message" in "reason" (or "detail"). ' +
      'If it prints a "fault" object, prints no JSON, or fails, do the same with its error text. ' +
      'Do not run any other command, load any skill, or try another way.',
    { label, phase, schema, model: 'haiku', effort: 'low' },
  )
}

// An agent ended with no answer: record it with mach interrupted, wait as it says (1, 5, then 15 minutes), and say whether to start
// the same step again. Each try is counted for the same step only; a step whose worker answered starts the count again.
const interruptions = {}
async function pickUp(ticket, action, key, phaseName) {
  const seen = interruptions[ticket] && interruptions[ticket].key === key ? interruptions[ticket] : { key, tries: 0 }
  seen.tries += 1
  interruptions[ticket] = seen
  const answer = await clerk(`interrupted ${ticket} --step ${action} --why no-answer --by belt`, PICKUP, `${ticket}: its ${action} agent ended without an answer`, phaseName)
  const read = cleanPickUp(answer, seen.tries, PICKUP_TRIES)
  log(`${ticket}: ${read.reason}`)
  if (!read.go) return read
  for (let n = 0; n < MAX_WAIT_CALLS; n++) {
    const waited = await clerk(`interrupted ${ticket} --wait`, WAITED, `${ticket}: waiting to start the ${action} step again`, phaseName)
    if (!waited) return { go: false, recorded: true, reason: 'the agents could not be reached while waiting to start the step again; nothing done so far is lost' }
    if (waited.ready === true) break
  }
  return read
}
function interrupted(ticket, stage, read, stations) {
  return { ticket, outcome: 'interrupted', stage: stage || '', waiting_for: read.recorded ? 'a person: carry it on (decide)' : 'its next run',
    reason: read.reason, recorded: read.recorded, stations }
}

// `seated` is the panel that came with the step (mach next --seat started the round); without one, a relay asks for it.
async function review(ticket, seated) {
  const panel = seated || await clerk(`review-start ${ticket}`, PANEL, `${ticket}: seat the panel`, 'Review')
  if (!panel || !panel.seats || !panel.seats.length) {
    // A refusal is an object ({code, message, next}) from review-start, or the step's own seat_refused words.
    const refused = panel && panel.refused
    const said = refused && typeof refused === 'object' ? refused.message : refused
    return typeof said === 'string' && said.trim() ? said.trim() : 'the review panel could not be seated'
  }
  // Every seat is a fresh agent that sees only its own prompt: a role, and where to look. A seat whose agent ended with no
  // answer is started again, alone, after a wait.
  const read = cleanSeats(panel.seats, REVIEWER)
  for (const note of read.notes) log(`${ticket}: ${note}`)
  let seats = read.seats
  if (!seats.length) return 'the review panel could not be seated'
  for (;;) {
    const said = await parallel(seats.map(seat => () => {
      const opts = { agentType: seat.agent_type, label: `${ticket}: ${seat.role} reviewer`, phase: 'Review' }
      if (seat.model) opts.model = seat.model
      return start(seat.prompt, opts)
    }))
    const missing = (said || []).find(item => item instanceof NotStarted)
    if (missing) return missing
    const ended = seats.filter((seat, index) => (said || [])[index] === null || (said || [])[index] === undefined)
    if (!ended.length) break
    const read = await pickUp(ticket, 'review', 'review@seats', 'Review')
    if (!read.go) return read
    seats = ended
  }
  delete interruptions[ticket]
  const tally = await clerk(`review-tally ${ticket}`, TALLY, `${ticket}: tally`, 'Review')
  log(`${ticket}: review ${tally ? tally.outcome : 'could not be tallied'}`)
  return null
}

// A plan the build station builds in lanes: one builder per lane, all at once, each with exactly the agent type, model and
// prompt the station printed, passed on unchanged. Lanes that come in batches (more lanes than free places), and a lane given
// back to the same holder because its builder stopped part way, are all asked for inside this one step, so the guard against
// a station repeating sees one step. A lane whose builder comes back twice without another task done is handed back to the
// cell (its finished tasks land at the join, the rest are built one at a time after it), and the ticket carries on to the join.
const MAX_LANES_AT_ONCE = 8 // the belt's own fixed maximum, whatever a relay reports
const MAX_LANE_ROUNDS = 24 // a backstop: each round starts or hands back at least one lane, and a lane that does not move is handed back
async function buildLanes(ticket) {
  const last = {} // each lane's tasks done when it was last started
  const stalls = {} // how many times a lane came back with no more tasks done
  const said = {} // what each lane's builder last reported
  const excused = new Set() // lanes whose builder ended with no answer in the last batch: not a stall
  let own = '' // the lanes' holder when this run has none of its own: the first answer makes one
  const holder = () => (HOLDER || !own ? '' : ' --holder ' + own)
  for (let round = 0; round < MAX_LANE_ROUNDS; round++) {
    const asked = await clerk(`lanes-start ${ticket}${HOLDER ? '' : ' --holder ' + (own || 'new')}`, LANES, `${ticket}: which lanes now?`, 'Build')
    const read = cleanLanes(asked, MAX_LANES_AT_ONCE, ticket, PROJECTS, HOLDER || own || cleanHolder(asked && asked.holder))
    if (read.error) return { outcome: 'error', reason: `the lanes could not be read: ${read.error}` }
    const answer = read.answer
    if (!HOLDER && !own) own = cleanHolder(answer.holder)
    if (answer.status === 'OPEN') {
      const stuck = answer.lanes.filter(lane => lane.lane in last && lane.done <= last[lane.lane] && (stalls[lane.lane] || 0) >= 1)
      if (stuck.length) {
        // The reason is fixed words: a builder's own report is never put on a command line.
        for (const lane of stuck) {
          const handed = cleanJoin(await clerk(`lanes-hand-back ${ticket} --lane ${lane.lane} --reason "its builder stopped twice without finishing another task"${holder()}`,
            JOIN, `${ticket}: hand lane ${lane.lane} back`, 'Build'))
          if (handed.error) return { outcome: 'error', reason: `the hand-back could not be read: ${handed.error}` }
          log(`${ticket}: ${handed.status === 'HANDED_BACK' ? '' : `lane ${lane.lane} not handed back: `}${handed.reason}`)
          if (handed.then !== 'lanes-start') {
            return { outcome: 'stopped', stage: 'building', waiting_for: handed.needs || 'a person', reason: handed.reason, next: handed.next, last_report: said[lane.lane] || '' }
          }
        }
        continue
      }
      for (const lane of answer.lanes) {
        // A lane whose builder ended with no answer last time did not stall: it is started again where it stopped.
        if (lane.lane in last && !excused.has(lane.lane)) stalls[lane.lane] = lane.done > last[lane.lane] ? 0 : (stalls[lane.lane] || 0) + 1
        last[lane.lane] = lane.done
      }
      excused.clear()
      log(`${ticket}: ${answer.lanes.length} lane builder${answer.lanes.length > 1 ? 's' : ''} at work at once (${answer.lanes.map(lane => `${lane.lane}: ${lane.tasks.join(', ')}`).join('; ')})`)
      const reports = await parallel(answer.lanes.map(lane => () => {
        const opts = { agentType: lane.agent_type, label: `${ticket}: lane ${lane.lane}`, phase: 'Build' }
        if (lane.model) opts.model = lane.model
        return start(lane.prompt, opts)
      }))
      const missing = (reports || []).find(item => item instanceof NotStarted)
      if (missing) return setupFault(ticket, 'building', 'A lane\'s builder', missing)
      answer.lanes.forEach((lane, index) => { said[lane.lane] = typeof (reports || [])[index] === 'string' ? reports[index].slice(0, 1500) : '' })
      const ended = answer.lanes.filter((lane, index) => (reports || [])[index] === null || (reports || [])[index] === undefined)
      if (ended.length) {
        for (const lane of ended) excused.add(lane.lane)
        const read = await pickUp(ticket, 'build-lanes', 'build-lanes', 'Build')
        if (!read.go) return { outcome: 'interrupted', stage: 'building', waiting_for: read.recorded ? 'a person: carry it on (decide)' : 'its next run', reason: read.reason, recorded: read.recorded }
      } else {
        delete interruptions[ticket]
      }
      continue
    }
    if (answer.then === 'lanes-join') {
      const joined = cleanJoin(await clerk(`lanes-join ${ticket}${holder()}`, JOIN, `${ticket}: join the lanes`, 'Build'))
      if (joined.error) return { outcome: 'error', reason: `the join could not be read: ${joined.error}` }
      log(`${ticket}: ${joined.status === 'JOINED' ? 'lanes joined' : joined.status === 'INTERACTION' ? 'lanes joined; they do not pass together yet' : 'lanes not joined'}: ${joined.reason}`)
      if (joined.then === 'next') return null
      if (joined.then === 'lanes-start') continue
      return { outcome: 'stopped', stage: 'building', waiting_for: joined.needs || 'a person', reason: joined.reason, next: joined.next }
    }
    if (answer.then === 'next') {
      if (answer.status === 'SEQUENTIAL') log(`${ticket}: no lanes now, built one task at a time: ${answer.reason}`)
      return null
    }
    if (answer.then === 'lanes-start') continue
    return { outcome: 'stopped', stage: 'building', waiting_for: answer.needs || 'a person', reason: answer.reason, next: answer.next }
  }
  return { outcome: 'stuck', stage: 'building', reason: `the lanes were still not all built after ${MAX_LANE_ROUNDS} rounds`,
    next: 'Everything is kept. Run the ticket again and every lane carries on where it stopped.' }
}

// `prepare` is "build" when the schedule starts a ticket that has no plan yet: it goes as far as the build station
// and returns to the queue, to be scheduled again with its plan known.
async function runTicket(ticket, prepare) {
  const done = []
  let said = '' // what the last worker reported, passed on if the ticket gets stuck
  let last = ''
  let repeats = 0
  for (let i = 0; i < MAX_STEPS; i++) {
    const sayNamed = named && !namedOnce.has(ticket)
    if (sayNamed) namedOnce.add(ticket)
    // --seat: a review step comes back with its round started and its seats named, so no second relay asks. Not when the run
    // stops before review, nor when review has just run: then the station is asked the old way, after the checks below.
    const seat = until !== 'review' && !last.startsWith('review@')
    const asked = await clerk(`next ${ticket} --headless --belt${seat ? ' --seat' : ''}${sayNamed ? ' --by-person' : ''}`, STEP, `${ticket}: what next?`, 'Preflight')
    if (asked === null || asked === undefined) {
      // The relay itself ended with no answer: the API or the network is likely down, and this script cannot wait without an agent.
      return interrupted(ticket, '', { recorded: false, reason: 'the relay that asks for the next step ended without an answer: the API or the network is likely down. Nothing done so far is lost.' }, done)
    }
    // A ticket a person named is never refused because another worker has it: mach takes the step over and says so first.
    for (const warning of (asked && Array.isArray(asked.warnings) ? asked.warnings : []).slice(0, 5)) log(`${ticket}: ${String(warning).slice(0, 400)}`)
    const read = cleanStep(asked, AGENT_TYPES)
    if (read.error) {
      return { ticket, outcome: 'error', reason: `the next step could not be read: ${read.error}`, stations: done }
    }
    if (read.note) log(`${ticket}: ${read.note}`)
    const step = read.step
    if (step.stop || step.action === 'stop') {
      if (step.needs === 'taken-over') {
        // Another person took this ticket over: this run's part stops here, and only a person naming it again takes it back.
        return { ticket, outcome: 'taken-over', stage: step.stage || '', waiting_for: 'nothing: a person took it over', reason: step.reason, stations: done }
      }
      return { ticket, outcome: 'stopped', stage: step.stage || '', waiting_for: step.needs || '', reason: step.reason, stations: done }
    }
    if (until && step.action === until) {
      return { ticket, outcome: 'stopped', stage: step.stage || '', waiting_for: `a person: stopped before ${until}, as asked`, reason: step.reason, stations: done }
    }
    if (prepare && step.action === prepare) {
      return { ticket, outcome: 'prepared', stage: step.stage || '', reason: `planned; it returns to the schedule before ${prepare}`, stations: done }
    }
    // The same step twice with no change of stage means the worker is not getting through.
    const key = `${step.action}@${step.stage || ''}`
    repeats = key === last ? repeats + 1 : 0
    last = key
    // A build comes round more than once by design: it stops where its tests are handed out, and a finish that fails
    // opens a repair task for a builder up to three times.
    const most = step.action === 'build' ? 5 : 2
    if (repeats >= most) {
      return { ticket, outcome: 'stuck', stage: step.stage || '', reason: `the ${step.action} station ran ${most === 2 ? 'twice' : `${most} times`} without moving the ticket on`, last_report: said, stations: done }
    }
    done.push(step.action)
    if (step.action === 'review') {
      const refused = seat && typeof asked.seat_refused === 'string' ? asked.seat_refused.trim() : ''
      const seats = seat && Array.isArray(asked.seats) ? asked.seats.filter(item => item && typeof item.prompt === 'string' && item.prompt.trim()) : []
      const problem = await review(ticket, refused ? { refused, seats: [] } : seats.length ? { seats } : null)
      if (problem instanceof NotStarted) return setupFault(ticket, step.stage, 'The review panel', problem, done)
      if (problem && typeof problem === 'object') return interrupted(ticket, step.stage, problem, done)
      if (problem) return { ticket, outcome: 'error', reason: problem, stations: done }
      continue
    }
    if (step.action === 'build-lanes') {
      const stopped = await buildLanes(ticket)
      if (stopped) return { ticket, ...stopped, stations: done }
      continue
    }
    // Before a plan is written, scouts look up where each part of it belongs, all at the same time, and MACH writes
    // their lines into the plan's skeleton. Whatever they miss the contract engineer looks up itself, so nothing here
    // ever stops the plan step.
    if (step.action === 'plan') await scoutPlan(ticket)
    // A build's tests are written at the same time, one agent each, before the builder carries on: a builder cannot
    // start agents, so it stops where several tests come next and the belt hands them out here. When none are due this
    // asks once and starts nothing.
    if (step.action === 'build') await testsAtOnce(ticket)
    const opts = { label: `${ticket}: ${step.action}`, phase: PHASE[step.action] || 'Build' }
    // The worker and the model are both the station's choice: the model is the project's setting, or the one this machine
    // stepped down to, and it is passed whether or not the step names an agent type.
    if (step.agent_type) opts.agentType = step.agent_type
    if (step.agent_type.includes(':')) REVIEWER = step.agent_type.split(':')[0] + ':reviewer'
    if (step.model) opts.model = step.model
    const reported = await start(step.prompt, opts)
    if (reported instanceof NotStarted) return setupFault(ticket, step.stage, `The ${step.action} step's worker`, reported, done)
    if (reported === null || reported === undefined) {
      // Its agent died on an API or network error (or was skipped): not about the work. Wait, then ask for the same step again; this
      // start again is not a repeat of the step and costs no step.
      const read = await pickUp(ticket, step.action, key, opts.phase)
      if (!read.go) return interrupted(ticket, step.stage, read, done)
      done.pop()
      repeats -= 1
      i -= 1
      continue
    }
    delete interruptions[ticket]
    said = typeof reported === 'string' ? reported.slice(0, 1500) : ''
  }
  return { ticket, outcome: 'stuck', reason: `still not finished after ${MAX_STEPS} steps`, stations: done }
}

// Nothing starts unless the folder really is a MACH project: a wrong folder would make every ticket look new.
// One question answers that and what the audit needs.
const check = await clerk('preflight', STATUS, 'check the project', 'Preflight')
if (!check || check.is_mach_project !== true) {
  return { error: `${where.project} is not a MACH project (no .factory folder), so nothing was started. Run the workflow from the project's folder.` }
}
// This run's own project folder, as the run started in it and as mach names it (its links resolved): a lane's workdir must be in it.
const PROJECTS = [where.project, check.project].filter(value => typeof value === 'string' && value.trim())

// The audit measures the whole repository, so refresh it once here rather than once per ticket.
const status = check
if (status && (status.audit_state === 'missing' || status.audit_state === 'stale')) {
  log(`The readiness audit is ${status.audit_state}; running it once before any ticket starts.`)
  await agent("Use the MACH audit skill in the project's own folder: /mach-audit", { label: 'readiness audit', phase: 'Preflight', model: 'sonnet' })
}

// Each ticket lives in its own cell on its own branch, but tickets that touch the same files, or several High-risk
// ones, do not run together. mach schedule decides what may start; this pool only asks it again whenever a ticket
// finishes, and starts what it names.
function scheduleCommand(pending, running) {
  const flags = (sequential ? ' --sequential' : limit ? ` --limit ${limit}${byPerson ? ' --by-person' : ''}` : '') + (named ? ' --named' : '')
  // One --running per ticket: `--running A B` would make B a ticket to schedule.
  return `schedule ${pending.join(' ')}${running.map(ticket => ' --running ' + ticket).join('')}${flags}`
}

async function pool(list) {
  const results = []
  const order = list.filter(ticket => USABLE_ID.test(ticket))
  for (const ticket of list.filter(ticket => !USABLE_ID.test(ticket))) {
    results.push({ ticket: ticket.slice(0, 60), outcome: 'error', reason: 'not a usable ticket ID, so it was not started' })
  }
  let pending = order.slice()
  const running = new Map()
  const prepared = {}
  let held = []
  let problem = ''
  while (pending.length || running.size) {
    let consumed = false
    if (pending.length) {
      const asked = await clerk(scheduleCommand(pending, [...running.keys()]), SCHEDULE, 'what may start?', 'Preflight')
      const plan = cleanSchedule(asked, pending, [...running.keys()], MAX_AT_ONCE)
      problem = plan.error || ''
      held = plan.held || []
      for (const item of plan.start || []) {
        pending = pending.filter(ticket => ticket !== item.ticket)
        consumed = true
        if (item.until && prepared[item.ticket]) {
          results.push({ ticket: item.ticket, outcome: 'stuck', reason: 'it was prepared twice without reaching the line: its plan is still not recorded' })
          continue
        }
        log(`${item.ticket}: starting${item.until ? ' (as far as ' + item.until + ', then scheduled again)' : ''}`)
        running.set(item.ticket, runTicket(item.ticket, item.until).then(result => ({ ticket: item.ticket, result }), () => ({ ticket: item.ticket, result: null })))
      }
    }
    if (!running.size) {
      if (pending.length && consumed) continue // every start was a stuck ticket: ask again about the rest
      break
    }
    const finished = await Promise.race([...running.values()])
    running.delete(finished.ticket)
    const result = finished.result || { ticket: finished.ticket, outcome: 'error', reason: 'the run for this ticket failed' }
    if (result.outcome === 'prepared') {
      prepared[finished.ticket] = true
      pending = order.filter(ticket => ticket === finished.ticket || pending.includes(ticket)) // back in the queue, in the order given
      continue
    }
    results.push(result)
  }
  // Nothing is running and nothing may start: the rest wait, each with the schedule's reason.
  for (const ticket of pending) {
    const why = held.find(item => item.ticket === ticket)
    results.push(problem
      ? { ticket, outcome: 'error', reason: `the schedule could not be read: ${problem}` }
      : { ticket, outcome: 'held', reason: why ? why.why : 'the schedule did not start it', waiting_for_tickets: why ? why.after : [] })
  }
  return results
}

const report = await pool(tickets)
for (const result of report) {
  log(`${result.ticket}: ${result.outcome}${result.waiting_for ? ', waiting for ' + result.waiting_for : ''}`)
}

// Learn: when enough tickets have finished, the observe station measures them and files one tuning ticket,
// and that ticket runs through the same line. Rule changes are never written directly.
// Inside a supervised Factory execution, mach's status reports no pass due and no tuning ticket, and refuses every
// ticket but the execution's own: the pass is separate work that the supervisor leaves for a person.
phase('Learn')
let learned = 'no observe pass was due'
const after = await clerk('preflight', STATUS, 'is an observe pass due?', 'Learn')
if (after && after.observe_due === true) {
  await agent('Use the MACH observe skill unattended: /mach-observe --auto', { label: 'observe pass', phase: 'Learn' })
  learned = 'an observe pass ran'
}
const settled = after && after.observe_due === true ? await clerk('preflight', STATUS, 'any tuning ticket to run?', 'Learn') : after
const tuning = ((settled && settled.factory_tuning_ready) || []).filter(id => !tickets.includes(id))
if (tuning.length) {
  log(`Running the tuning ticket${tuning.length > 1 ? 's' : ''} ${tuning.join(', ')} through the line.`)
  for (const result of await pool(tuning)) report.push(result)
  learned += `; tuning ticket${tuning.length > 1 ? 's' : ''} ${tuning.join(', ')} ran`
}
return {
  learning: learned,
  tickets: report,
  waiting_on_a_person: report.filter(r => r.outcome === 'stopped' && r.waiting_for !== 'nothing').map(r => `${r.ticket}: ${r.waiting_for || r.reason}`),
  finished: report.filter(r => r.outcome === 'stopped' && r.waiting_for === 'nothing').map(r => r.ticket),
  held: report.filter(r => r.outcome === 'held').map(r => `${r.ticket}: ${r.reason}`),
  taken_over: report.filter(r => r.outcome === 'taken-over').map(r => `${r.ticket}: ${r.reason}`),
  interrupted: report.filter(r => r.outcome === 'interrupted').map(r => `${r.ticket}: ${r.reason}`),
  problems: report.filter(r => !['stopped', 'held', 'taken-over', 'interrupted'].includes(r.outcome)).map(r => `${r.ticket}: ${r.reason}`),
}
