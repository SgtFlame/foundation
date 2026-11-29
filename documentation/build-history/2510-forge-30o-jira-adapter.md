## Part 30o (Jira)

`tasks.jira` (`features/tasks/tracker/jira`, `jirasim`): `tasks.tracker@1` on Jira Cloud REST v2 with email and API token. Statuses are lists and moves go through transitions (`invalid` when none reaches the list); the idempotency key is the label `axiom-<key>`; versions are `updated` normalized to RFC 3339 UTC; changes are polled by JQL with a 24-hour margin filtered client-side. Documented in `Tasks.md` › *Built in forge 30o (Jira)*. Iteration 30o is built with Linear.
