## Part 30j: the Asana adapter

`tasks.asana` (`features/tasks/tracker/asana`, `asanasim`): `tasks.tracker@1` on Asana's REST API with a personal access token, polling `/events` with sync tokens (a 412 is a full resync). The checklist is the task's subtasks, our key `external.gid`, a comment's key a visible last line. Documented in `Tasks.md` › *Built in forge 30j*. Later tracker adapters: ids of events become job ids and subjects, so keep them to letters, digits, `-` and `_`; `providers.Client` drops a failure body, so a type needing it (Asana's 412 sync token) reads it in `Message`.
