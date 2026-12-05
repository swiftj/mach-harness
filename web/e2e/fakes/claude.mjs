#!/usr/bin/env node
// Scripted stand-in for `claude`, for the free and deterministic interview in the lifecycle suite.
//
// It answers the host's capability probes (--version, --help, auth status) and, for each interview
// turn, emits the stream-json shapes the host parses (the same shapes as
// apps/studio/internal/testkit/fakeclaude.go, which were recorded from the real Claude Code). Turns
// come from config.json beside this file; every call's argv and working folder are recorded in
// calls/<n>.json so a test can assert the host launched it the documented way.
//
// config.json: {"fixture": <a valid spec to copy>, "mach": <the mach program>, "turns": [...]}.
//
// Turn kinds:
//   question    a well-formed interview question (❓ **Qn** - **Title**: ... / ➡️ ...)
//   write_spec  writes a complete, valid spec and why for the slice into the draft workspace (as the
//               real interviewer would with its Write tool), runs `slice check`, then says so
//   summary     says the turn's own text (the video capture's closing message)
import { spawnSync } from "node:child_process";
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const read = (name, fallback) => {
  try {
    return readFileSync(join(here, name), "utf8");
  } catch {
    return fallback;
  }
};

// A probe ends by throwing STOP, never with process.exit: Node 24 sometimes crashes in process.exit (exit 139).
const STOP = Symbol("stop");
process.on("uncaughtException", (error) => {
  if (error === STOP) return;
  process.stderr.write(`stand-in claude: ${error?.stack ?? error}\n`);
  process.exitCode = 70;
});
const answer = (text) => {
  process.stdout.write(text);
  throw STOP;
};

const args = process.argv.slice(2);
if (args.length === 1 && args[0] === "--version") answer("2.1.322 (Claude Code)\n");
if (args.length === 1 && args[0] === "--help") {
  answer("Usage: claude [options]\n  --restricted  Restricted mode\n  --permission-prompts <target>  Who answers permission prompts\n");
}
if (args[0] === "auth" && args[1] === "status") answer('{"loggedIn": true}\n');

const config = JSON.parse(read("config.json", "{}"));
const calls = join(here, "calls");
mkdirSync(calls, { recursive: true });
const n = readdirSync(calls).length;
writeFileSync(join(calls, `${String(n).padStart(3, "0")}.json`), JSON.stringify({ argv: args, cwd: process.cwd(), env_names: Object.keys(process.env).sort() }));

const after = (flag) => args[args.indexOf(flag) + 1];
const session = args.includes("--resume") ? after("--resume") : after("--session-id");
const found = args.join(" ").match(/SLICE-\d{3,}/);
const sliceId = found ? found[0] : "SLICE-000";
const draft = join(process.cwd(), ".factory", "studio", "draft");
const turns = config.turns ?? [];
const turn = n < turns.length ? turns[n] : { kind: "question", title: "Anything else", number: n + 1 };

const out = (obj) => process.stdout.write(JSON.stringify(obj) + "\n");

function say(mid, text) {
  out({ type: "stream_event", event: { type: "message_start", message: { id: mid, role: "assistant" } }, parent_tool_use_id: null });
  // Python's len and slicing count code points; so does this.
  const chars = [...text];
  const half = Math.floor(chars.length / 2);
  for (const part of [chars.slice(0, half).join(""), chars.slice(half).join("")]) {
    out({ type: "stream_event", event: { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: part } }, parent_tool_use_id: null, api_message_id: mid });
  }
}

function tool(tid, name, input, result = "ok") {
  out({ type: "assistant", message: { id: "msg_t" + tid, content: [{ type: "tool_use", id: tid, name, input }] }, parent_tool_use_id: null });
  out({ type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: tid, content: result }] }, parent_tool_use_id: null });
}

const question = (number, title, body, recommendation, preface = "From the draft: an admin invites a teammate by email.") =>
  `${preface}\n\n❓ **Q${number}** - **${title}**: ${body}\n\n➡️ ${recommendation}`;

function specText() {
  const lines = readFileSync(config.fixture, "utf8").split(/\r?\n/).filter((line) => !line.includes("(Deferred to"));
  if (lines.at(-1) === "") lines.pop();
  const at = lines.indexOf("### Out of scope") + 2;
  lines.splice(at, 0, "- None.");
  return lines.join("\n").replaceAll("SLICE-001", sliceId) + "\n";
}

const whyText = () => `# Intent: Invite a teammate

- **Slice:** ${sliceId} at specs/slices/${sliceId}-invite-teammate.md
- **Status:** Ready for approval

## Why

- **Problem:** An admin cannot bring a colleague in.
- **Who it is for:** A workspace admin.
- **Success looks like:** The colleague receives an invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** ${sliceId}: An admin invites one teammate.

## Constraints

- None.

## Risk

- **Tier:** High
- **Reason:** It grants access.

## Deferred work

- None.
`;

out({ type: "system", subtype: "init", cwd: process.cwd(), apiKeySource: "none", session_id: session });
const kind = turn.kind ?? "question";

/** Runs MACH's program as the real interviewer does through its Bash tool (an allowed operation), with --json as the skill spells it. */
function mach(...argv) {
  const done = spawnSync(config.mach, ["studio", ...argv, "--json", "--project", process.cwd()], { encoding: "utf8" });
  return done.stdout || done.stderr || "";
}
const spelled = (...argv) => `${config.mach} studio ${argv.join(" ")} --json`;

if (n === 0) tool("toolu_s0", "Bash", { command: spelled("slice", "resume", sliceId) }, mach("slice", "resume", sliceId));
tool(`toolu_r${n}`, "Read", { file_path: join(draft, "product", "slices", sliceId + ".json") });
let final;
if (kind === "write_spec") {
  const specPath = join(draft, "specs", "slices", `${sliceId}-invite-teammate.md`);
  const whyPath = join(draft, "product", "intents", `${sliceId}.md`);
  for (const [path, text, tid] of [[specPath, specText(), `toolu_ws${n}`], [whyPath, whyText(), `toolu_ww${n}`]]) {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, text);
    tool(tid, "Write", { file_path: path, content: "(omitted)" });
  }
  tool(`toolu_c${n}`, "Bash", { command: spelled("slice", "check", sliceId, "--ready") }, mach("slice", "check", sliceId, "--ready"));
  final = turn.text ?? "I wrote the specification and the why. The engine's check passes with no open questions, so it is ready for you to approve.";
} else if (kind === "summary") {
  final = turn.text;
} else {
  final = question(turn.number ?? n + 1, turn.title ?? "Who it is for",
    turn.body ?? "Is this slice for a workspace admin who invites one teammate by email?",
    turn.recommendation ?? "Yes. The slice is done when the invitation is sent.");
}
say(`msg_n${n}`, "Let me look at the draft first.");
say(`msg_f${n}`, final);
out({ type: "result", subtype: "success", is_error: false, total_cost_usd: Math.round(0.01 * (n + 1) * 10000) / 10000,
  model_usage_since_last_result: { "claude-sonnet-5-5": { costUSD: 0.01 } }, permission_denials: [], session_id: session });
