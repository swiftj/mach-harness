# Change record: LOCAL-001

Written by the MACH merge station when this change landed: how it was specified, planned, built, verified and reviewed. It is text taken from the ticket's working files, with likely secrets masked, mentions and issue references broken, and long text cut. Each evidence file is named here with its SHA-256. The files themselves are kept after cleanup, in the project's local archive (`.factory/archive/`), only when the project keeps archives or a person decided something on this ticket; a file that was kept can be checked against its hash here.

## Ticket

- Ticket: LOCAL-001
- Title: Invite a teammate by email
- Slice: SLICE-001
- Spec: specs/slices/SLICE-001-invite-teammate.md
- Risk tier: Medium
- App type: library

## Why

> # Intent: Invite a teammate by email
>
> - **Ticket:** LOCAL-001 (local)
> - **Slice:** SLICE-001 at specs/slices/SLICE-001-invite-teammate.md
> - **Mode:** Interactive
> - **Status:** Ready for contracts
>
> ## Why
>
> - **Problem:** Admins cannot add teammates.
> - **Who it is for:** Workspace admin
> - **Success looks like:** An admin adds a teammate without help.
>
> ## Goal ancestry
>
> - **Goal:** Not stated.
> - **Epic:** Not stated.
> - **Ticket:** LOCAL-001: Invite teammates
> - **Slice:** SLICE-001: an admin invites one teammate by email
>
> ## Constraints
>
> - None.
>
> ## Risk
>
> - **Tier:** Medium
> - **Reason:** Ordinary product behavior.
>
> ## Deferred work
>
> - None.

## Effects on shipped behaviour

Shipped rules read at commit `753276840e17789e7ca81ee4bd6401dcadceb23c`.

- None: this slice changes no shipped behaviour.

## Plan

Tasks, in the plan's order:

- T01 [test] Table-driven test of rules R1 to R5 — 'tests/test_invite.py' (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04) (done)
- T02 [impl] Invitation service — 'app/invite.py' (FR-01, FR-02) (done)
- T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03) (done)
- T04 [impl] Failure handling (FR-06, FR-08) (done)
- T05 [docs] Describe invitations in the README (FR-01) (done)
- R1-T01 [docs] Explain round 1 (FR-01) — 'README.md' (done)

Architecture decisions in force when it was planned:

- ADR-0000: Test project: Python standard library, unittest, no storage, not deployed (digest `f430b9b36f20e08c505edda69d2645deb0a883beb387817ba652dd916c31f64a`)

Exceptions to an architecture decision, recorded by a person:

- None.

## Verification

### Run 1 of 2: PASS

Review loop 0, at commit `697f3a714bd9a2f06c6c6b849f0851dc20ebd891`, recorded 2026-12-04T13:27:25+00:00. Test suite rerun by the verifier: passed.

- AC-01 (scenario): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- AC-02 (scenario): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- AC-03 (scenario): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R1 (matrix rule): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R2 (matrix rule): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R3 (matrix rule): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R4 (matrix rule): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R5 (matrix rule): pass. Evidence: evidence/previous-1/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).

Other evidence files from this run:

- evidence/previous-1/contract-check.log (SHA-256 `083af7ddb87821d8814f2b02e720ceb4c0f2dadfaf2da1c1664673e5e014036d`)
- evidence/previous-1/test-suite.log (SHA-256 `fafccd25d752f7386fc0df3e844c56ed357ad3710514d06914222710f167c3a0`)

### Run 2 of 2: PASS

Review loop 1, at commit `fee4d7ec1ef3c4ce86eb334d743adf5cc567537f`, recorded 2026-12-04T13:27:28+00:00. Test suite rerun by the verifier: passed.

- AC-01 (scenario): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- AC-02 (scenario): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- AC-03 (scenario): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R1 (matrix rule): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R2 (matrix rule): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R3 (matrix rule): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R4 (matrix rule): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).
- R5 (matrix rule): pass. Evidence: evidence/consumer-run.log (SHA-256 `77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124`).

Other evidence files from this run:

- evidence/contract-check.log (SHA-256 `b5a9af6b992dddfec354e61fcef3e488f3148ec7f42a46ab4fa67616a77bb726`)
- evidence/test-suite.log (SHA-256 `03c5fdf15ea8c371c3ff3c6af7302c49f77d96eed80a6faf5c30f6d787cd6aa7`)

## Review

### Round 1: REJECTED

Risk tier Medium; 1 approvals, 2 needed; reviewed commit `697f3a714bd9a2f06c6c6b849f0851dc20ebd891`; decided 2026-12-04T13:27:27+00:00.

Votes:

- architecture: REJECT
- product: REJECT
- security: APPROVE

Findings:

- architecture, blocker: **Email is never validated** The function ignores its argument; validate the address before sending anything. Cites: FR-01. File: app/invite.py:2.
- product, blocker: **Email is never validated** The function ignores its argument; validate the address before sending anything. Cites: FR-01. File: app/invite.py:2.

Security scan: nothing flagged.

### Round 2: APPROVED

Risk tier Medium; 3 approvals, 2 needed; reviewed commit `fee4d7ec1ef3c4ce86eb334d743adf5cc567537f`; decided 2026-12-04T13:27:28+00:00.

Votes:

- architecture: APPROVE
- product: APPROVE
- security: APPROVE

Findings:

- None.

Security scan: nothing flagged.

## Build

Revision 1 was the last build. Tests seen failing before their code was written: 2.

Overrides the builder recorded, each with its reason:

- None.

## Commits

- Approved by review: `fee4d7ec1ef3c4ce86eb334d743adf5cc567537f`
- This record was added on top of: `fee4d7ec1ef3c4ce86eb334d743adf5cc567537f`
- The commit that adds this record, and the merge into the main branch, come after it was written: Git's history and the run record (`.factory/archive/runs.jsonl`) name them.

## For MACH

Facts for release qualification, read by MACH from the main branch. Do not edit: a record changed after it landed no longer counts.

<!-- mach:change-record version=2 -->
```json
{
 "blockers": [],
 "blockers_recorded": 0,
 "commits": {
  "approved": "fee4d7ec1ef3c4ce86eb334d743adf5cc567537f",
  "base": "fee4d7ec1ef3c4ce86eb334d743adf5cc567537f",
  "revalidated": null
 },
 "contracts": [],
 "depends_on": [],
 "epic_id": null,
 "issue": null,
 "review": {
  "blockers": 0,
  "exceptions": [],
  "head": "fee4d7ec1ef3c4ce86eb334d743adf5cc567537f",
  "human_approval": null,
  "human_approval_required": false,
  "outcome": "APPROVED",
  "risk": "Medium",
  "round": 2
 },
 "revision": null,
 "slice_id": "SLICE-001",
 "spec": {
  "path": "specs/slices/SLICE-001-invite-teammate.md",
  "sha256": "2a6790b0ed6424e684b2364849172f643ec02b511fdae81ec9ada2468fdacaee"
 },
 "ticket_id": "LOCAL-001",
 "verification": {
  "checks": {
   "AC-01": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "AC-02": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "AC-03": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "R1": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "R2": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "R3": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "R4": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   },
   "R5": {
    "evidence": [
     "consumer-run.log"
    ],
    "note": "Called invite() as a consumer and observed the expected outcome and unchanged seat count.",
    "result": "pass"
   }
  },
  "checks_recorded": 8,
  "evidence_files": [
   {
    "file": "consumer-run.log",
    "sha256": "77c2ca150b61c7330da139378ffd3940d093f1bd74a1294689345d27e15b5124"
   },
   {
    "file": "contract-check.log",
    "sha256": "b5a9af6b992dddfec354e61fcef3e488f3148ec7f42a46ab4fa67616a77bb726"
   },
   {
    "file": "test-suite.log",
    "sha256": "03c5fdf15ea8c371c3ff3c6af7302c49f77d96eed80a6faf5c30f6d787cd6aa7"
   }
  ],
  "head": "fee4d7ec1ef3c4ce86eb334d743adf5cc567537f",
  "status": "PASS"
 },
 "version": 2
}
```
