# Review findings for LOCAL-001, round 1

Outcome: REJECTED. architecture: REJECT, security: APPROVE, product: REJECT.

## Blockers: each must be fixed

1. **Email is never validated** (architecture; `app/invite.py:2`). Breaks: FR-01. The function ignores its argument; validate the address before sending anything.
2. **Email is never validated** (product; `app/invite.py:2`). Breaks: FR-01. The function ignores its argument; validate the address before sending anything.
