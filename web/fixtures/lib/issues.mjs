// What the Factory and other product managers write on GitHub, for the scenarios that play them: the texts of a slice's
// issue body, an approval comment, a status comment and an idea's issue body, exactly as MACH writes them (0.38.1's
// skills/ticket/scripts/issue_rules.py, which MACH's program keeps unchanged), and the reading of a slice issue's
// marker. Only what the scenarios use; every input is the scenario's own, so nothing here checks it as MACH does.
import { createHash } from "node:crypto";

export const textSha256 = (text) => createHash("sha256").update(text, "utf8").digest("hex");

// ---- a small change's identifiers (M18) ----

function smallSuffix(small) {
  if (!small) return "";
  const widened = small.widened;
  return ` kind=small change=${small.change}` + (small.shipped_rule ? ` rule=${small.shipped_rule}` : "") +
    (widened ? ` widened=${widened.rule ?? "asked"}@${widened.at}` : "");
}

function smallLine(small) {
  const what = small.change === "fix" ? `a fix to ${small.shipped_rule}` : "an adjustment";
  return `- Small change: ${what}` + (small.widened ? ", now a full slice" : "") + "\n";
}

// ---- a slice's issue ----

export function sliceMarker(sliceId, revision, epic, depends, specSha, whySha, { jira = null, mocks = null, small = null } = {}) {
  const listed = depends.map((n) => `#${n}`).join(",") || "none";
  return `<!-- mach:slice id=${sliceId} revision=${revision} epic=#${epic} depends=${listed}\n` +
    `     spec-sha256=${specSha} why-sha256=${whySha}${jira ? ` jira=${jira}` : ""}${mocks ? ` mocks=${mocks}` : ""}${smallSuffix(small)} -->\n`;
}

/** A slice's issue body: the marker, then the why and the spec exactly as approved (no design mocks). */
export function sliceIssueBody(sliceId, revision, epic, depends, why, spec, { follows = null, jira = null, small = null } = {}) {
  let head = sliceMarker(sliceId, revision, epic, depends, textSha256(spec), textSha256(why), { jira, small });
  if (follows !== null) head += `Changes #${follows}, which has shipped.\n`;
  if (jira) head += `Jira: ${jira}\n`;
  return head + "## Why\n" + why + "\n## Specification\n" + spec;
}

const MARKER = /^<!-- mach:slice id=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) epic=#([0-9]{1,9}) depends=(none|#[0-9]{1,9}(?:,#[0-9]{1,9})*)\n {5}spec-sha256=([0-9a-f]{64}) why-sha256=([0-9a-f]{64})(?: jira=(\S+))?(?: mocks=([0-9a-f]{64}))?/;

/** The marker of a slice issue's body: {slice_id, revision, epic, depends, spec_sha256, why_sha256, jira}; null when it has none. */
export function parseSliceBody(body) {
  const found = typeof body === "string" ? MARKER.exec(body.replaceAll("\r\n", "\n")) : null;
  if (!found) return null;
  return { slice_id: found[1], revision: Number(found[2]), epic: Number(found[3]),
    depends: found[4] === "none" ? [] : found[4].split(",").map((part) => Number(part.slice(1))),
    spec_sha256: found[5], why_sha256: found[6], jira: found[7] ?? null };
}

/** The comment that records a product manager's approval of one revision of a slice. */
export function approvalComment(sliceId, revision, login, specSha, whySha, { jira = null, mocks = null, small = null } = {}) {
  return `Approved in MACH Product Studio by ${login}: ${sliceId}, revision ${revision}.\n\n` +
    `- Specification SHA-256: \`${specSha}\`\n- Why SHA-256: \`${whySha}\`\n` + (jira ? `- Jira: \`${jira}\`\n` : "") +
    (mocks ? `- Design mocks SHA-256: \`${mocks}\`\n` : "") + (small ? smallLine(small) : "") + "\n" +
    `<!-- mach:approval id=${sliceId} revision=${revision} by=${login} spec-sha256=${specSha} why-sha256=${whySha}` +
    `${jira ? ` jira=${jira}` : ""}${mocks ? ` mocks=${mocks}` : ""}${smallSuffix(small)} -->`;
}

// ---- the Factory's status comments ----

const BREAK = "​"; // a zero-width space: a mention or an issue reference that notifies and links nobody

/** Text made safe to post: every mention and issue reference broken (the scenarios' texts need no other cleaning). */
const quiet = (text) => text.replace(/(#|\bGH-|\/issues\/|\/pull\/|\/discussions\/)(?=[0-9])/gi, (m) => m + BREAK).replace(/@(?=[A-Za-z0-9_])/g, "@" + BREAK);

const statusKey = (moment, refs, nonce) => textSha256(nonce + "\n" + moment + "\n" + [...refs].sort().join("\n")).slice(0, 16);

/** A status comment the Factory writes on a slice's issue: {moment, key, body}. */
export function comment(moment, refs, nonce, question = null) {
  const slices = refs.filter((r) => r.startsWith("SLICE-")).map((r) => r.split("@")[0]);
  const revisions = refs.filter((r) => r.startsWith("SLICE-") && r.includes("@r")).map((r) => r.split("@r")[1]);
  const pulls = refs.filter((r) => r.startsWith("#"));
  let text;
  if (moment === "picked") text = `Taken into MACH Product Studio as ${slices[0]}.`;
  else if (moment === "ready") text = `${slices[0]}, made from this request, is ready to be built: ${pulls[0]}.`;
  else if (moment === "building") text = `The MACH Factory has started building ${slices[0]} revision ${revisions[0]}.`;
  else if (moment === "question") {
    const quoted = quiet(question).split(/\r\n|\n|\r/).map((line) => "> " + line).join("\n");
    text = `The builders need the product manager's answer before ${slices[0]} revision ${revisions[0]} can be planned. ` +
      `Answer it in MACH Product Studio and mark the slice ready again. Their question, as written:\n\n${quoted}`;
  } else if (moment === "shipped") text = `${slices[0]} revision ${revisions[0]} is merged into the integration branch. The MACH Factory closes this issue.`;
  else if (moment === "blocked") text = `Work on ${slices[0]} revision ${revisions[0]} is blocked and waits for an engineer.`;
  else if (moment === "changed") {
    text = `${slices[0]} changed to revision ${revisions[1]} while revision ${revisions[0]} was being built. ` +
      "The work in progress is not changed; an engineer decides whether to finish it or start again.";
  } else throw new Error(`unknown moment ${moment}`);
  const key = statusKey(moment, refs, nonce);
  return { moment, key, body: `${text}\n\n<!-- mach:status v1 moment=${moment} key=${key} -->` };
}

// ---- an idea's issue ----

const IDEA_SECTIONS = [["problem", "Problem"], ["outcome", "Proposed outcome"], ["affected", "Affected users and systems"],
  ["constraints", "Constraints"], ["open_questions", "Open questions"]];

/** The issue body for an idea: the hidden marker, then the five headed sections in order. */
export function ideaBody(parts) {
  const blocks = ["<!-- mach:idea v1 -->"];
  for (const [key, heading] of IDEA_SECTIONS) blocks.push(`## ${heading}\n\n${parts[key].replaceAll("\r\n", "\n").trim()}`);
  return blocks.join("\n\n") + "\n";
}
