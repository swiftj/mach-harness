// A stand-in for the workflow runtime around workflows/belt.js whose agents are answered by the Go test
// (beltjs_test.go): each agent() call is one line "REQ {json}" on standard output, and its answer one JSON line on
// standard input. A relay's command line goes to Go whole, which runs it with the real command tree; `copy` then does what
// the relay agent is told to do with what it printed. Workers (builders, the audit, the observe pass) are Go's stand-ins.
const readline = require('readline')
const waiting = new Map()
let lastId = 0
readline.createInterface({ input: process.stdin }).on('line', line => {
  const said = JSON.parse(line)
  const resolve = waiting.get(said.id)
  waiting.delete(said.id)
  resolve(said.answer)
})
function ask(request) {
  return new Promise(resolve => {
    const id = ++lastId
    waiting.set(id, resolve)
    process.stdout.write('REQ ' + JSON.stringify({ id, ...request }) + '\n')
  })
}

// copy is the relay's report, as its instructions say: the schema's fields copied from the JSON the command printed, an
// empty string or list for one null or absent; for a refusal, a fault or no JSON, the refusal copied where the report has
// a "refused" field, action/outcome/status "ERROR", every true/false field false, and the message in reason or detail.
function copy(got, schema) {
  const props = (schema && schema.properties) || {}
  const raw = got && got.out && typeof got.out === 'object' && !Array.isArray(got.out) ? got.out : null
  const failed = !raw || got.code !== 0 || !!raw.refused || !!raw.fault
  const said = raw && raw.refused ? raw.refused.message : raw && raw.fault ? raw.fault.message : `exit ${got ? got.code : '?'} and no JSON`
  const report = {}
  for (const [key, spec] of Object.entries(props)) {
    let value = raw ? raw[key] : undefined
    if (key === 'in_force' && raw && raw.ceiling) value = raw.ceiling.in_force
    if (value === null || value === undefined) value = spec.type === 'string' ? '' : spec.type === 'array' ? [] : undefined
    if (value !== undefined) report[key] = value
  }
  if (failed) {
    for (const key of ['action', 'outcome', 'status']) if (key in props) report[key] = 'ERROR'
    const into = ['reason', 'detail'].find(key => key in props)
    if (into) report[into] = said
    for (const [key, spec] of Object.entries(props)) if (spec.type === 'boolean') report[key] = false
    if ('refused' in props && raw && raw.refused) report.refused = raw.refused
  }
  return report
}

let live = 0
let most = 0
const logs = []
async function agent(prompt, opts) {
  opts = opts || {}
  const block = prompt.match(/```bash\n(.*)\n```/)
  if (block) return copy(await ask({ kind: 'relay', line: block[1], label: opts.label || '' }), opts.schema)
  if (opts.label === 'locate mach') return ask({ kind: 'locate', prompt })
  live++
  most = Math.max(most, live)
  try {
    return await ask({ kind: 'worker', prompt, agent_type: opts.agentType || '', model: opts.model || '', label: opts.label || '' })
  } finally {
    live--
  }
}
async function parallel(fns) { return Promise.all(fns.map(fn => fn())) }
function phase() {}
function log(message) { logs.push(message) }
async function workflow(args, agent, parallel, pipeline, phase, log, budget) {
__BODY__
}
workflow(__ARGS__, agent, parallel, null, phase, log, null).then(
  result => process.stdout.write('DONE ' + JSON.stringify({ result, logs, most }) + '\n', () => process.exit(0)),
  error => process.stdout.write('DONE ' + JSON.stringify({ thrown: String(error && error.stack || error), logs, most }) + '\n', () => process.exit(0)),
)
