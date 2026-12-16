#!/usr/bin/env node
// Stand-in for gh: keeps issues, labels, comments and sub-issues in the JSON file $FAKE_GH_STATE and never touches the
// network. It answers exactly the calls MACH's program makes, the way gh and GitHub do (the stand-in 0.38.1's Python
// suite used for GitHub issues, FAKE_GH in tests/test_mach_product_issues.py, ported call for call).
//
// The end-to-end suites and the fixture generator (web/fixtures) both put it first on PATH as `gh`. Two things are
// added for the suites:
// - every call's full argument vector and working folder, one JSON line each, in $FAKE_GH_STATE.calls;
// - an exclusive lock ($FAKE_GH_STATE.lock, a folder) for the whole call, so the host's calls and a terminal's (or a
//   test's own change through lib/world.mjs) never interleave a read and a write.
//
// What a test can set in the state file:
//   me                the login signed in; signed_in: false signs it out
//   accounts          {login: {id, role}}; everyone_writes: false makes an unknown login's permission a 404
//   fail              {key: message}: the call with that key fails with the message ("*" for every call);
//                     fail_once: [key]: only once
//   lose              [key]: the call with that key is done, then its answer is lost
//   sub_issues_off    sub-issues are not available (404)
//   pulls             the open pull requests `pr list` answers
//   clock, clock_offset  the stand-in's own clock (see tick)
//   hidden            [numbers]: `issue list` leaves these issues out, as if they were made a moment after it read
//                     GitHub; except the first listing of a label right after the stand-in made an issue with that
//                     label (the look-again after making an issue). hidden_look_again: true leaves them out of that
//                     listing too (the look-again missed them as well).
// A call's key: "issue create:<first label>", "issue edit labels", "issue edit body", "issue comments", "issue list",
// "issue edit assignees", "issue view", "issue comment", "issue close", "issue pin", "label list", "label create", "repo view", "pr list",
// "api user", "api issue", "api events", "api comments", "api PATCH comment", "api permission",
// "api GET sub_issues", "api POST sub_issues", "api PATCH priority".
import { appendFileSync, mkdirSync, readFileSync, rmdirSync, statSync, writeFileSync } from "node:fs";

const path = process.env.FAKE_GH_STATE;
const args = process.argv.slice(2);

// A call ends by throwing STOP with process.exitCode set, never with process.exit: Node 24 sometimes crashes in
// process.exit (exit 139), which would read to MACH as GitHub failing.
const STOP = Symbol("stop");
let held = false;
process.on("uncaughtException", (error) => {
  if (error === STOP) return;
  if (held) unlock();
  process.stderr.write(`stand-in gh: ${error?.stack ?? error}\n`);
  process.exitCode = 70;
});

// ---- the lock: a folder made atomically; one left by a stand-in that died is taken after 30 seconds ----
const lock = path + ".lock";
const sleeper = new Int32Array(new SharedArrayBuffer(4));
for (let tries = 0; ; tries++) {
  try {
    mkdirSync(lock);
    held = true;
    break;
  } catch (error) {
    if (error.code !== "EEXIST") throw error;
    try {
      if (Date.now() - statSync(lock).mtimeMs > 30_000) rmdirSync(lock);
    } catch {
      // gone in the meantime
    }
    Atomics.wait(sleeper, 0, 0, tries < 50 ? 5 : 20);
  }
}
function unlock() {
  try {
    rmdirSync(lock);
  } catch {
    // already gone
  }
}

appendFileSync(path + ".calls", JSON.stringify({ argv: args, cwd: process.cwd() }) + "\n");

const state = JSON.parse(readFileSync(path, "utf8"));
(state.calls ??= []).push(args);

function done(code = 0) {
  writeFileSync(path, JSON.stringify(state));
  unlock();
  held = false;
  process.exitCode = code;
  throw STOP;
}
const say = (text) => process.stdout.write(text + "\n");
const complain = (text) => process.stderr.write(text + "\n");
const value = (flag, fallback = null) => (args.includes(flag) ? args[args.indexOf(flag) + 1] : fallback);
const values = (flag) => args.flatMap((a, i) => (a === flag ? [args[i + 1]] : []));
const issues = (state.issues ??= {});
const labels = (state.labels ??= []);
const accounts = (state.accounts ??= {});
const repo = state.repo;
const account = (login) => accounts[login] ?? { id: 5000 + [...login].reduce((sum, c) => sum + c.codePointAt(0), 0), role: "write" };
const two = (n) => String(n).padStart(2, "0");

function tick() {
  state.clock = (state.clock ?? 0) + 1;
  if ("clock_offset" in state) {
    // M20: a test that lets days pass reads this machine's clock, moved on by that many seconds
    return new Date(Date.now() + state.clock_offset * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
  }
  const c = state.clock;
  return `2026-11-17T${two(10 + Math.floor(c / 3600))}:${two(Math.floor(c / 60) % 60)}:${two(c % 60)}Z`;
}

function event(i, kind, name) {
  const me = state.me;
  (i.events ??= []).push({ event: kind, label: name, login: me, id: account(me).id, type: "User", app: false, at: tick() });
  i.updatedAt = i.events.at(-1).at;
}

const apiPath = () => args.find((a) => a.startsWith("repos/") || a === "user");

function key() {
  if (args[0] === "api") {
    const method = value("--method", "GET");
    const p = apiPath();
    if (p === "user") return "api user";
    if (p.endsWith("/sub_issues/priority")) return "api PATCH priority";
    if (p.includes("/sub_issues")) return `api ${method} sub_issues`;
    if (p.includes("/events")) return "api events";
    if (p.includes("/issues/comments/")) return `api ${method} comment`;
    if (p.includes("/comments")) return "api comments";
    if (p.endsWith("/permission")) return "api permission";
    return "api issue";
  }
  let k = args.slice(0, 2).join(" ");
  if (args[0] === "issue" && args[1] === "create") k += ":" + (values("--label")[0] ?? "");
  if (args[0] === "issue" && args[1] === "edit") {
    k += args.includes("--add-label") || args.includes("--remove-label") ? " labels"
      : args.includes("--add-assignee") || args.includes("--remove-assignee") ? " assignees" : " body";
  }
  if (args[0] === "issue" && args[1] === "view" && value("--json") === "comments") k = "issue comments";
  return k;
}

const k = key();
if (state.signed_in === false && k === "api user") {
  complain("To get started with GitHub CLI, please run:  gh auth login");
  done(1);
}
const fails = (state.fail ??= {});
if (k in fails || "*" in fails) {
  const message = fails[k] || fails["*"];
  if ((state.fail_once ?? []).includes(k)) {
    delete fails[k];
    state.fail_once.splice(state.fail_once.indexOf(k), 1);
  }
  complain(message);
  done(1);
}
const lose = (state.lose ?? []).includes(k);
if (lose) state.lose.splice(state.lose.indexOf(k), 1);

function issueJSON(i, fields) {
  const out = {};
  for (const f of fields.split(",")) {
    if (f === "url") out[f] = i.url || `https://github.com/${repo}/issues/${i.number}`;
    else if (f === "comments") {
      out[f] = i.comments.map((c) => ({ author: { login: c.login }, body: c.body, ...(c.created_at ? { createdAt: c.created_at } : {}) }));
    } else if (f === "assignees") out[f] = (i.assignees ?? []).map((login) => ({ login }));
    else out[f] = i[f] ?? null;
  }
  return out;
}

function find(n) {
  const i = issues[String(n)];
  if (i === undefined) {
    complain(`GraphQL: Could not resolve to an issue or pull request with the number of ${n}.`);
    done(1);
  }
  return i;
}
const byID = (ident) => Object.values(issues).find((i) => i.id === ident);
const bodyFrom = () => (args.includes("--body-file") ? readFileSync(value("--body-file"), "utf8") : value("--body"));
const labelNames = (i) => i.labels.map((l) => l.name);
const is = (a, b) => args[0] === a && args[1] === b;

if (is("repo", "view")) {
  say(JSON.stringify({ nameWithOwner: repo }));
} else if (k === "api user") {
  say(JSON.stringify({ login: state.me }));
} else if (is("issue", "list")) {
  const want = value("--label");
  const st = value("--state", "open");
  const lookingAgain = state.just_made !== undefined && state.just_made === want;
  delete state.just_made;
  const hidden = lookingAgain && !state.hidden_look_again ? [] : (state.hidden ?? []);
  const found = Object.values(issues)
    .sort((a, b) => a.number - b.number)
    .filter((i) => labelNames(i).includes(want) && (st === "all" || i.state === st.toUpperCase()) && !hidden.includes(i.number));
  say(JSON.stringify(found.map((i) => issueJSON(i, value("--json"))).slice(0, Number(value("--limit")))));
} else if (is("issue", "view")) {
  say(JSON.stringify(issueJSON(find(args[2]), value("--json"))));
} else if (is("issue", "create")) {
  for (const name of values("--label")) {
    if (!labels.includes(name)) {
      complain(`could not add label: '${name}' not found`);
      done(1);
    }
  }
  const number = state.next_number ?? 1;
  state.next_number = number + 1;
  const issue = { number, id: 9000 + number, title: value("--title"), body: bodyFrom(), state: "OPEN",
    labels: values("--label").map((name) => ({ name })), comments: [], events: [], sub_issues: [],
    author: { login: state.me }, updatedAt: tick() };
  issues[String(number)] = issue;
  if (state.hidden) state.just_made = values("--label")[0] ?? "";
  for (const name of values("--label")) event(issue, "labeled", name);
  say(`https://github.com/${repo}/issues/${number}`);
} else if (is("issue", "edit")) {
  const i = find(args[2]);
  if (args.includes("--title")) i.title = value("--title");
  if (args.includes("--body-file")) {
    i.body = bodyFrom();
    i.updatedAt = tick();
  }
  for (const name of values("--add-label")) {
    if (!labels.includes(name)) {
      complain(`could not add label: '${name}' not found`);
      done(1);
    }
    if (!labelNames(i).includes(name)) {
      i.labels.push({ name });
      event(i, "labeled", name);
    }
  }
  for (const name of values("--remove-label")) {
    if (labelNames(i).includes(name)) {
      i.labels = i.labels.filter((l) => l.name !== name);
      event(i, "unlabeled", name);
    }
  }
  // 0.53.0: who is refining a slice. GitHub refuses a login that cannot be assigned on the repository (one not in accounts).
  for (const login of values("--add-assignee")) {
    if (!(login in accounts)) {
      complain(`failed to update https://github.com/${repo}/issues/${i.number}: could not assign user: '${login}' not found`);
      done(1);
    }
    if (!(i.assignees ??= []).includes(login)) i.assignees.push(login);
  }
  for (const login of values("--remove-assignee")) i.assignees = (i.assignees ?? []).filter((a) => a !== login);
  if (args.includes("--add-assignee") || args.includes("--remove-assignee")) i.updatedAt = tick();
} else if (is("issue", "comment")) {
  const at = tick();
  const me = state.me;
  state.next_cid = (state.next_cid ?? 70000) + 1;
  find(args[2]).comments.push({ login: me, id: account(me).id, cid: state.next_cid, body: bodyFrom(), created_at: at, updated_at: at });
  find(args[2]).updatedAt = at;
} else if (is("issue", "close")) {
  find(args[2]).state = "CLOSED";
  find(args[2]).updatedAt = tick();
} else if (is("issue", "pin")) {
  find(args[2]).pinned = true;
} else if (is("pr", "list")) {
  const head = args.includes("--head") ? value("--head") : null;
  say(JSON.stringify((state.pulls ?? [])
    .filter((p) => (head === null || p.head === head) && (p.state ?? "open") === "open")
    .map((p) => ({ ...p, headRefName: p.head ?? null }))));
} else if (is("label", "list")) {
  say(JSON.stringify(labels.map((name) => ({ name }))));
} else if (is("label", "create")) {
  if (labels.includes(args[2]) && !args.includes("--force")) {
    // as gh does: --force updates a label that is already there
    complain(`label with name "${args[2]}" already exists; use \`--force\` to update its color and description`);
    done(1);
  }
  if (!labels.includes(args[2])) labels.push(args[2]);
} else if (args[0] === "api") {
  const p = args.find((a) => a.startsWith("repos/"));
  const parts = p.split("?")[0].split("/");
  const jq = value("--jq", "");
  if (k === "api issue") {
    const i = find(parts[4]);
    if (jq.includes("updated_at")) {
      say(JSON.stringify({ number: i.number, state: i.state.toLowerCase(), title: i.title, body: i.body,
        labels: labelNames(i), updated_at: i.updatedAt ?? null }));
    } else say(JSON.stringify({ id: i.id }));
  } else if (k === "api events") {
    for (const e of find(parts[4]).events ?? []) say(JSON.stringify(e));
  } else if (k === "api comments") {
    for (const c of find(parts[4]).comments) {
      say(JSON.stringify({ login: c.login, id: c.id ?? account(c.login).id, type: c.type ?? "User", app: c.app ?? false,
        created_at: c.created_at ?? null, updated_at: c.updated_at ?? null, body: c.body, comment_id: c.cid ?? null }));
    }
  } else if (k === "api PATCH comment") {
    const cid = Number(parts.at(-1));
    const c = Object.values(issues).flatMap((i) => i.comments).find((c) => c.cid === cid);
    if (c === undefined || c.login !== state.me) {
      complain("gh: Not Found (HTTP 404)");
      done(1);
    }
    c.body = JSON.parse(readFileSync(value("--input"), "utf8")).body;
    c.updated_at = tick();
  } else if (k === "api permission") {
    const login = parts.at(-2);
    if (!(login in accounts) && !(state.everyone_writes ?? true)) {
      complain("gh: Not Found (HTTP 404)");
      done(1);
    }
    const role = account(login).role;
    say(JSON.stringify({ permission: { maintain: "write", triage: "read" }[role] ?? role, role_name: role }));
  } else if (state.sub_issues_off && k.includes("sub_issues")) {
    complain("gh: Not Found (HTTP 404)");
    done(1);
  } else if (k === "api GET sub_issues") {
    for (const child of find(parts[4]).sub_issues) say(JSON.stringify({ id: child, number: byID(child).number }));
  } else if (k === "api POST sub_issues") {
    const child = Number(value("-F").split("=")[1]);
    for (const other of Object.values(issues)) other.sub_issues = (other.sub_issues ?? []).filter((c) => c !== child);
    find(parts[4]).sub_issues.push(child);
  } else if (k === "api PATCH priority") {
    const fields = Object.fromEntries(values("-F").map((f) => f.split("=")));
    const children = find(parts[4]).sub_issues;
    const child = Number(fields.sub_issue_id);
    children.splice(children.indexOf(child), 1);
    if ("after_id" in fields) children.splice(children.indexOf(Number(fields.after_id)) + 1, 0, child);
    else children.splice(children.indexOf(Number(fields.before_id)), 0, child);
  }
}
if (lose) {
  complain("Post https://api.github.com/graphql: net/http: request canceled (Client.Timeout exceeded)");
  done(1);
}
done();
