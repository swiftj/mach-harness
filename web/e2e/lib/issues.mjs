// What the Factory and other product managers write on GitHub, for the suites that play them: a slice's issue body,
// an approval comment and the builders' question comment, exactly as MACH writes them (apps/mach/internal/issues/rules,
// 0.38.1's issue_rules.py unchanged), and the reading of a slice issue. Only what the suites use; every input is the
// suite's own, so nothing here checks it as MACH does. (Copied from web/fixtures/lib/issues.mjs, which e2e does not
// depend on.)
import { createHash } from "node:crypto";

export const textSha256 = (text) => createHash("sha256").update(text, "utf8").digest("hex");

/** The labels that say where the builders are with a slice (rules.SliceStateLabels). */
export const SLICE_STATE_LABELS = ["mach:ready", "mach:building", "mach:question", "mach:shipped"];

// ---- a slice's issue ----

function sliceMarker(sliceId, revision, epic, depends, specSha, whySha) {
  const listed = depends.map((n) => `#${n}`).join(",") || "none";
  return `<!-- mach:slice id=${sliceId} revision=${revision} epic=#${epic} depends=${listed}\n` +
    `     spec-sha256=${specSha} why-sha256=${whySha} -->\n`;
}

/** A slice's issue body: the marker, then the why and the spec exactly as approved. */
export function sliceIssueBody(sliceId, revision, epic, depends, why, spec) {
  return sliceMarker(sliceId, revision, epic, depends, textSha256(spec), textSha256(why)) + "## Why\n" + why + "\n## Specification\n" + spec;
}

const MARKER = /^<!-- mach:slice id=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) epic=#([0-9]{1,9}) depends=(none|#[0-9]{1,9}(?:,#[0-9]{1,9})*)\n {5}spec-sha256=([0-9a-f]{64}) why-sha256=([0-9a-f]{64})/;

/**
 * A slice issue's body read back: {slice_id, revision, epic, depends, spec_sha256, why_sha256, why, spec}; null when it
 * has no marker. The why is what lies between the first "## Why" line and the first "## Specification" line after it.
 */
export function parseSliceBody(body) {
  const text = typeof body === "string" ? body.replaceAll("\r\n", "\n") : "";
  const found = MARKER.exec(text);
  if (!found) return null;
  const whyAt = text.indexOf("\n## Why\n") + "\n## Why\n".length;
  const specAt = text.indexOf("\n## Specification\n", whyAt);
  return { slice_id: found[1], revision: Number(found[2]), epic: Number(found[3]),
    depends: found[4] === "none" ? [] : found[4].split(",").map((part) => Number(part.slice(1))),
    spec_sha256: found[5], why_sha256: found[6],
    why: text.slice(whyAt, specAt), spec: text.slice(specAt + "\n## Specification\n".length) };
}

/** The comment that records a product manager's approval of one revision of a slice. */
export function approvalComment(sliceId, revision, login, specSha, whySha) {
  return `Approved in MACH Product Studio by ${login}: ${sliceId}, revision ${revision}.\n\n` +
    `- Specification SHA-256: \`${specSha}\`\n- Why SHA-256: \`${whySha}\`\n` + "\n" +
    `<!-- mach:approval id=${sliceId} revision=${revision} by=${login} spec-sha256=${specSha} why-sha256=${whySha} -->`;
}

// ---- the builders' question ----

const BREAK = "​"; // a zero-width space: a mention or an issue reference that notifies and links nobody

/** Text made safe to post: every mention and issue reference broken. */
const quiet = (text) => text.replace(/(#|\bGH-|\/issues\/|\/pull\/|\/discussions\/)(?=[0-9])/gi, (m) => m + BREAK).replace(/@(?=[A-Za-z0-9_])/g, "@" + BREAK);

const statusKey = (moment, refs, nonce) => textSha256(nonce + "\n" + moment + "\n" + [...refs].sort().join("\n")).slice(0, 16);

/** The Factory's status comment asking the product manager the builders' question on a slice revision ("SLICE-001@r2"). */
export function questionComment(ref, nonce, question) {
  const [slice, revision] = ref.split("@r");
  const quoted = quiet(question).split(/\r\n|\n|\r/).map((line) => "> " + line).join("\n");
  const text = `The builders need the product manager's answer before ${slice} revision ${revision} can be planned. ` +
    `Answer it in MACH Product Studio and mark the slice ready again. Their question, as written:\n\n${quoted}`;
  return `${text}\n\n<!-- mach:status v1 moment=question key=${statusKey("question", [ref], nonce)} -->`;
}
