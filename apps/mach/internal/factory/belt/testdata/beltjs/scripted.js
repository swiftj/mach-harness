// A stand-in for the workflow runtime around workflows/belt.js, with every relay answered from a script (beltjs_test.go
// fills the four markers). The relays' command lines are collected whole in `relays`, and the test checks each against
// the real command tree; `asked` holds them without the program, the project and --json, as the tests read them.
const stages = __STAGES__
const asked = []
const relays = []
const logs = []
const workers = []
const scheduleSays = __RULES__
const PREFIX = '/x/.factory/bin/mach '
const SUFFIX = ' --project /p --json'
async function agent(prompt, opts) {
  opts = opts || {}
  const dies = scheduleSays.dies || {}
  if (opts.label === 'locate mach') {
    const found = { project: '/p', mach: '/x/.factory/bin/mach' }
    if ('holder' in scheduleSays) found.holder = scheduleSays.holder
    scheduleSays.located = (scheduleSays.located || 0) + 1
    return found
  }
  const block = prompt.match(/```bash\n(.*)\n```/)
  if (!block && dies[prompt] > 0) { dies[prompt]--; asked.push(`DIED ${prompt}`); return null }
  const lane = prompt.match(/^Build lane (L[0-9]+) of MACH ticket ([A-Z]+)/)
  if (!block && lane) { // a lane builder: the scripted lanes-start answers say what came of it
    asked.push(`Lane ${lane[1]} ${lane[2]} ${opts.agentType || ''} ${opts.model || ''}`.trim())
    return `built ${lane[1]}`
  }
  if (!block) { // a worker: move the ticket the way its station would
    const [verb, ticket] = prompt.split(' ')
    if (verb === 'Seat') { asked.push(`${prompt} ${opts.agentType || ''} ${opts.model || ''}`.trim()); return 'reviewed' }
    workers.push({ step: `${verb} ${ticket}`, agentType: opts.agentType || '', model: opts.model || '' })
    if (verb === 'Plan') stages[ticket] = scheduleSays.stuck_plan && scheduleSays.stuck_plan.includes(ticket) ? stages[ticket] : 'planned'
    if (verb === 'Build') stages[ticket] = scheduleSays.build_sticks ? stages[ticket] : 'approved'
    asked.push(`${verb} ${ticket}`)
    return 'done'
  }
  relays.push(block[1])
  if (!block[1].startsWith(PREFIX) || !block[1].endsWith(SUFFIX)) { asked.push(`MALFORMED ${block[1]}`); return {} }
  const command = block[1].slice(PREFIX.length, block[1].length - SUFFIX.length)
  asked.push(command)
  const bare = command.replace(/ --holder [0-9a-f]+$/, '')
  if (bare.startsWith('interrupted ')) {
    if (bare.endsWith('--wait')) return { ready: true, seconds_left: 0 }
    scheduleSays.recorded = (scheduleSays.recorded || 0) + 1
    return scheduleSays.recorded <= 3 ? { retry: true, stopped: false, said: `start ${scheduleSays.recorded} of 3`, wait_seconds: 60 }
      : { retry: false, stopped: true, said: 'A stopped; it waits for a person' }
  }
  if (bare === 'preflight') return { is_mach_project: true, project: '/p', audit_state: 'ok', observe_due: false, factory_tuning_ready: [] }
  if (bare.startsWith('review-start ')) {
    if (scheduleSays.panel_refused) return { refused: { code: 'review-refused', message: scheduleSays.panel_refused }, seats: [] }
    return { seats: [{ role: 'product', model: 'sonnet', agent_type: 'mach-reviewer', prompt: `Seat product ${bare.split(' ')[1]} asked` }] }
  }
  if (bare.startsWith('review-tally ')) { stages[bare.split(' ')[1]] = scheduleSays.review_sticks ? 'verified' : 'approved'; return { outcome: 'APPROVED' } }
  if (bare.startsWith('next ')) {
    const ticket = bare.split(' ')[1]
    const stage = stages[ticket]
    if ((scheduleSays.claimed || []).includes(ticket)) {
      return { action: 'stop', stop: true, reason: 'Another worker was handed the plan step at 09:00.', stage, needs: 'worker-in-cell', agent_type: '' }
    }
    if (stage === 'spec-ready') return { action: 'plan', stop: false, reason: 'r', stage, agent_type: '', model: 'opus', prompt: `Plan ${ticket}` }
    if (stage === 'lanes') return { action: 'build-lanes', stop: false, reason: 'r', stage: 'building', agent_type: '', prompt: '' }
    if (stage === 'planned' || stage === 'building') return { action: 'build', stop: false, reason: 'r', stage, agent_type: 'mach-builder', model: 'opus', prompt: `Build ${ticket}` }
    if (stage === 'verified') {
      const step = { action: 'review', stop: false, reason: 'r', stage, agent_type: '', prompt: '' }
      if (bare.includes(' --seat') && scheduleSays.seat_refused) step.seat_refused = scheduleSays.seat_refused
      else if (bare.includes(' --seat')) step.seats = [{ role: 'product', model: 'sonnet', agent_type: 'mach-reviewer', prompt: `Seat product ${ticket} with-step` }]
      return step
    }
    return { action: 'stop', stop: true, reason: 'approved', stage, needs: 'merge', agent_type: '' }
  }
  if (bare.startsWith('lanes-start ')) {
    const answer = (scheduleSays.lanes_start || []).shift() || { status: 'ERROR', reason: 'no answer scripted', then: '', lanes: [] }
    if (answer.then === 'next') stages[bare.split(' ')[1]] = 'planned'
    return answer
  }
  if (bare.startsWith('lanes-hand-back ')) {
    return (scheduleSays.hand_back || []).shift() || { status: 'ERROR', reason: 'no hand-back scripted', then: '' }
  }
  if (bare.startsWith('lanes-join ')) {
    const answer = scheduleSays.join || { status: 'ERROR', reason: 'no join scripted', then: '' }
    if (answer.then === 'next') stages[bare.split(' ')[1]] = 'approved'
    return answer
  }
  if (bare.startsWith('schedule ')) {
    if (scheduleSays.schedule_refused) return { refused: { code: 'unknown-ticket', message: scheduleSays.schedule_refused }, start: [], held: [], in_force: 0 }
    const words = bare.split(' ').slice(1)
    const pending = []
    const running = []
    for (let i = 0; i < words.length; i++) {
      if (words[i] === '--running') { running.push(words[++i]); continue }
      if (words[i] === '--limit') { i++; continue }
      if (!words[i].startsWith('--')) pending.push(words[i])
    }
    scheduleSays.runningSeen = (scheduleSays.runningSeen || []).concat([running])
    const start = []
    const held = []
    for (const ticket of pending) {
      const rule = (scheduleSays.hold || {})[ticket]
      if (rule && (rule === '*' || running.includes(rule) || start.some(item => item.ticket_id === rule))) {
        held.push({ ticket_id: ticket, why: `held behind ${rule}`, after: [rule] })
        continue
      }
      const prepare = stages[ticket] === 'spec-ready' || (scheduleSays.always_prepare || []).includes(ticket)
      start.push({ ticket_id: ticket, until: prepare ? 'build' : '' })
    }
    return { in_force: 3, start, held }
  }
  return {}
}
async function parallel(fns) { return Promise.all(fns.map(fn => fn())) }
function phase() {}
function log(message) { logs.push(message) }
async function workflow(args, agent, parallel, pipeline, phase, log, budget) {
__BODY__
}
workflow(__ARGS__, agent, parallel, null, phase, log, null)
  .then(result => process.stdout.write(JSON.stringify({ result, asked, relays, stages, logs, workers, says: scheduleSays })))
