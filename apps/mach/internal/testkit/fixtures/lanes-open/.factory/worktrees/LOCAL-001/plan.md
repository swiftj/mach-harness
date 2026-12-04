# Plan: SLICE-001: Invite a teammate by email

- **App type:** library
- **Risk tier:** Medium
- **Contracts:** None. This sample changes no boundary.
- **ADRs:** None.

## Contracts

- None.

## Tasks

### Lanes
- [ ] T01 [test] Table-driven test of rules R1 to R5 — `tests/test_invite.py` (FR-01, FR-02, FR-03, FR-04, FR-05, FR-07, INV-01, INV-02, INV-04)
- [ ] T02 [impl] Invitation service — `app/invite.py` (FR-01, FR-02)
- [ ] T03 [test] Scenarios — `tests/test_release.py` (AC-01, AC-02, AC-03, FR-06, FR-08, FR-09, INV-03)
- [ ] T04 [impl] Release — `app/release.py` (FR-06, FR-08)

### After the lanes
- [ ] T05 [docs] Describe invitations in the README — `README.md` (FR-01)

## File touch map

| File | Change | Tasks |
|------|--------|-------|
| `tests/test_invite.py` | create | T01 |
| `app/invite.py` | create | T02 |
| `tests/test_release.py` | create | T03 |
| `app/release.py` | create | T04 |
| `README.md` | modify | T05 |

## Engineering decisions

- None.
