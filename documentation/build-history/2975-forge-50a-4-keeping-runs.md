## Forge 50a-4: keeping workflow runs (iteration 50's engine done)

`Workflows.md` › *Built in forge 50a-4*: step items cut at 64 KB (`truncated`); the settings `keepDays`/`keepRuns`; `fn-workflows-prune` (tool `prune`, daily trigger `onDay`) and `fn-workflows-deleteRun` (tool `deleteRun`). Measured at about 150 ms a step. Part 50a is done: a later part reads a step's stored items knowing they may be cut, and deletes runs only through `deleteRun`.
