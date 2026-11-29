## Part 30o (Linear)

`tasks.linear` (`features/tasks/tracker/linear`, `linearsim`): `tasks.tracker@1` on Linear's GraphQL API with a personal API key. Linear lets a client choose an issue's or comment's id, so a create's key becomes a UUID and a retry finds it; a version is `updatedAt`; changes are polled by `updatedAt` and `createdAt` cursors. Documented in `Tasks.md` › *Built in forge 30o (Linear)*. Jira (30o's other half) follows the same shape. A GraphQL simulator dispatches on `operationName` and does not parse the query, so only a real recording checks the query text.
