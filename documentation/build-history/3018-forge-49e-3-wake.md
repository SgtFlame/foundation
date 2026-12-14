### Part 49e-3 follow-up: a child wakes its parent

Tony, 2026-12-12: a narrow permission lets a sub-assignment on another agent wake its parent. A manifest role's `appRuns` lets the app's own principal run agents holding that role (`authz.MayUseAgent`, `RBAC.md` › *Changed in forge 49e-3*); the Assignments app's `assignee` is `appRuns`, and `assignments.child.report` enqueues the parent's next turn as its agent. Later parts must know: an app runs only agents holding one of its `appRuns` roles, never others, so give that flag only to a role the app grants for work it resumes.
