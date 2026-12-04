# Plan: SLICE-001: Clearer expired invitation message

- **App type:** web
- **Risk tier:** Low
- **Contracts:** None. This slice changes no boundary.
- **ADRs:** None.

## Contracts

- None.

## Tasks

- [ ] T01 [test] The expired link says who to ask — `tests/test_expired.py` (FR-01, INV-01, AC-01)
- [ ] T02 [impl] The message — `web/expired.py` (FR-01, INV-01)

## File touch map

| File | Change | Tasks |
|------|--------|-------|
| `web/expired.py` | change | T02 |

## Engineering decisions

- None.
