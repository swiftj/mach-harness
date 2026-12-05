# Plan: SLICE-001: Invite a teammate by email

- **App type:** library
- **Risk tier:** Medium
- **Contracts:** None. This sample changes no boundary.
- **ADRs:** None.

## Contracts

- None.

## Tasks

- [x] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)
- [x] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)
- [x] T03 [test] Scenarios (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)
- [x] T04 [impl] Failure handling (FR-06, FR-08)
- [x] T05 [docs] Describe invitations in the README (FR-01)
- [x] R1-T01 [docs] Explain round 1 (FR-01) — `README.md`

## File touch map

| File | Change | Tasks |
|------|--------|-------|
| `tests/test_invite.py` | create | T01 |
| `app/invite.py` | create | T02, T04 |
| `tests/test_scenarios.py` | create | T03 |
| `README.md` | modify | T05 |

## Engineering decisions

- None.
