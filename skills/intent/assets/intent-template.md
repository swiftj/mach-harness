<!--
MACH intent template (mach-intent, stage 1). intent.md is the "why" for one ticket.
Keep every heading below. Replace every <placeholder> and delete every comment,
including this one; 'mach intent finalize' rejects leftovers.
Save as intent.md in the cell folder (the "intent_path" that 'mach intent open' prints).
Plain business language only. The slice spec holds the "what"; do not repeat its
requirements here, point to their IDs.
-->

# Intent: <Outcome-focused title, the same as the slice title>

- **Ticket:** <TICKET-ID> (<local | github | gitea-cli | jira | fossil | telemetry>)
- **Slice:** <SLICE-NNN> at <specs/slices/SLICE-NNN-slice-name.md>
- **Mode:** <Interactive | Headless>
- **Status:** <Ready for contracts | Open questions remain>

## Why

- **Problem:** <What is wrong or missing today, for whom>
- **Who it is for:** <The single actor of the slice>
- **Success looks like:** <The observable or measurable result that shows this worked>

## Goal ancestry

<!-- From the broadest goal down to this slice, so every agent that later touches the work can
     tell what it serves. Write "Not stated." for a level nobody gave; never invent one. -->
- **Goal:** <The business goal this serves, or "Not stated.">
- **Epic:** <The larger feature this slice is the first part of, or "Not stated.">
- **Ticket:** <TICKET-ID: ticket title>
- **Slice:** <SLICE-NNN: the slice outcome in one sentence>

## Constraints

<!-- Limits that come from outside the slice: deadlines, policies, compliance, things that must not
     change. Point at the invariants that enforce them. Use "- None." if there are none. -->
- <Constraint, and the INV-NN that enforces it if there is one>

## Risk

<!-- Risk follows where a rule is enforced, not what a file is called.
     High: the change touches the place a rule is enforced, or something that cannot be undone:
     server-side sign-in and permission checks, code that moves money, a database schema or
     migration, an existing published contract, or deleting stored data.
     Medium: ordinary product behavior, including a screen, component, hook or form check that
     shows or collects those things. A login page or a checkout form is Medium.
     A single-page app (and any client-only code) is High only where tokens are stored and handled,
     in the OAuth client settings, in security headers and the content-security policy, and in the
     API contract.
     Low: wording, documentation, or a setting switched off by default.
     For High, add a line '- **Rule:** <code>' naming one of: server-auth, money, database-schema,
     published-contract, data-deletion, client-token, oauth-client, security-headers,
     project-enforcement-point. Only a person lowers a tier, with a reason. -->
- **Tier:** <High | Medium | Low>
- **Reason:** <Why, in one sentence>

## Deferred work

<!-- One bullet per deferred feature with its reserved slice ID and, if one was filed, its ticket.
     Use "- None." if nothing was deferred. -->
- <Deferred feature> (SLICE-NNN<, ticket TICKET-ID>)
