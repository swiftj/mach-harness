# SLICE-020: Stop resending

> Epic: Team membership (EPIC-001). Slice issue: none.

## Summary

- **Actor:** Member
- **Trigger:** The member opens the page
- **Outcome:** The page is shown

## Scope

### In scope

- The page

### Out of scope

- Nothing else

## Preconditions

- The member is known

## Invariants


## Functional requirements

- **FR-01:** [Ubiquitous] The system SHALL show a new link instead of resending.

## Acceptance criteria

### Scenarios

#### AC-01: It works

- **Covers:** FR-01
- **Given** a member
- **When** the member opens the page
- **Then** the page is shown

## Effects on shipped behaviour

| Shipped rule | Effect | In this slice | Note |
|---|---|---|---|
| SLICE-002/FR-01 | retired | | Admins share a new link instead. |

## Open questions

- None.
