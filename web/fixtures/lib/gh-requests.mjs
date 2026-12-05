#!/usr/bin/env node
// The stand-in for gh that answers requests only (GitHub issues labelled as requests), as 0.38.1's Python suite had it
// (FAKE in tests/test_mach_requests.py, and with `can_create` the `issue create` tests/test_idea.py added), ported call
// for call. Its state is $FAKE_GH_STATE: "me" is an account ({login, id}), issues keep GitHub's own event objects,
// and comments are plain bodies (with their authors in comment_by).
//
// What a scenario can set in the state file: issue_fail {kind: message} ("*" for every call), missing_labels,
// lose_comment_answer, permissions {login: answer}, can_create.
import { readFileSync, writeFileSync } from "node:fs";

// A call ends by throwing STOP with process.exitCode set, never with process.exit: Node 24 sometimes crashes in
// process.exit (exit 139), which would read to MACH as GitHub failing.
const STOP = Symbol("stop");
process.on("uncaughtException", (error) => {
  if (error === STOP) return;
  process.stderr.write(`stand-in gh: ${error?.stack ?? error}\n`);
  process.exitCode = 70;
});

const path = process.env.FAKE_GH_STATE;
const state = JSON.parse(readFileSync(path, "utf8"));
const args = process.argv.slice(2);
function done(code = 0) {
  writeFileSync(path, JSON.stringify(state));
  process.exitCode = code;
  throw STOP;
}
const say = (text) => process.stdout.write(text + "\n");
const complain = (text) => process.stderr.write(text + "\n");
const value = (flag) => args[args.indexOf(flag) + 1];
const is = (a, b) => args[0] === a && args[1] === b;

if (["issue", "api", "repo", "label"].includes(args[0])) {
  (state.calls ??= []).push(args);
  const fails = state.issue_fail ?? {};
  const joined = args.join(" ");
  let kind = args[0] === "repo" ? "repo" : args[0] === "api" ? (joined.includes("/events") ? "events" : "permission") : `${args[0]} ${args[1]}`;
  if (is("issue", "view") && value("--json") === "comments") kind = "issue comments";
  const message = fails[kind] || fails["*"];
  if (message) {
    complain(message);
    done(1);
  }
  const issues = (state.issues ??= {});
  if (is("repo", "view")) {
    say(JSON.stringify({ nameWithOwner: state.repo }));
  } else if (is("issue", "list")) {
    const found = Object.values(issues)
      .sort((a, b) => a.number - b.number)
      .filter((i) => i.state === "OPEN" && i.labels.map((l) => l.name).includes(value("--label")));
    say(JSON.stringify(found.map((i) => ({ number: i.number, title: i.title, author: i.author, labels: i.labels, updatedAt: i.updatedAt }))
      .slice(0, Number(value("--limit")))));
  } else if (is("issue", "view")) {
    const issue = issues[args[2]];
    if (issue === undefined) {
      complain(`GraphQL: Could not resolve to an issue or pull request with the number of ${args[2]}.`);
      done(1);
    }
    if (value("--json") === "comments") {
      const authors = issue.comment_by ?? [];
      say(JSON.stringify({ comments: issue.comments.map((body, n) => ({ author: { login: n < authors.length ? authors[n] : "" }, body })) }));
    } else {
      const url = issue.url || `https://github.com/${state.repo}/issues/${args[2]}`;
      say(JSON.stringify(Object.fromEntries(value("--json").split(",").map((k) => [k, k === "url" ? url : issue[k]]))));
    }
  } else if (is("issue", "edit")) {
    const issue = issues[args[2]];
    const label = value("--add-label");
    if ((state.missing_labels ?? []).includes(label)) {
      complain(`could not add label: '${label}' not found`);
      done(1);
    }
    if (!issue.labels.map((l) => l.name).includes(label)) issue.labels.push({ name: label });
    issue.events.push({ event: "labeled", label: { name: label }, created_at: "2026-11-12T10:00:00Z", performed_via_github_app: null,
      actor: { login: state.me.login, id: state.me.id, type: "User" } });
  } else if (is("label", "create")) {
    state.missing_labels = (state.missing_labels ?? []).filter((l) => l !== args[2]);
  } else if (is("issue", "create") && state.can_create) {
    const number = String(Math.max(0, ...Object.keys(issues).map(Number)) + 1);
    const labels = args.flatMap((a, i) => (a === "--label" ? [{ name: args[i + 1] }] : []));
    issues[number] = { number: Number(number), title: value("--title"), body: readFileSync(value("--body-file"), "utf8"), state: "OPEN",
      updatedAt: "2026-11-20T09:00:00Z", author: { login: state.me.login, id: "U_me", is_bot: false }, labels, events: [], comments: [] };
    say(`https://github.com/${state.repo}/issues/${number}`);
  } else if (is("issue", "comment")) {
    const issue = issues[args[2]];
    issue.comments.push(value("--body"));
    const by = (issue.comment_by ??= []);
    while (by.length < issue.comments.length - 1) by.push("");
    by.push(state.me.login);
    if (state.lose_comment_answer) {
      complain("Post https://api.github.com/graphql: net/http: request canceled (Client.Timeout exceeded)");
      state.lose_comment_answer = false;
      done(1);
    }
  } else if (is("issue", "close")) {
    issues[args[2]].state = "CLOSED";
  } else if (args[0] === "api") {
    const apiPath = args.find((a) => a.startsWith("repos/"));
    if (apiPath.endsWith("/permission")) {
      const login = apiPath.split("/").at(-2);
      const answer = (state.permissions ?? {})[login];
      if (answer === undefined) {
        complain("gh: Not Found (HTTP 404)");
        done(1);
      }
      say(JSON.stringify(answer));
    } else {
      const issue = issues[apiPath.split("/")[4]];
      for (const e of issue.events) {
        // the same filter as collab.EVENTS_JQ
        if (e.event === "labeled" || e.event === "unlabeled") {
          const actor = e.actor ?? {};
          say(JSON.stringify({ event: e.event, label: e.label.name, login: actor.login ?? null, id: actor.id ?? null,
            type: actor.type ?? null, app: e.performed_via_github_app != null, at: e.created_at }));
        }
      }
    }
  }
}
done();
