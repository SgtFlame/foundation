### Part 30i: the Trello adapter (forge 30i)
- **Built** (Foundation `features/tasks/tracker/trello`, documented in `Tasks.md` › *Built in forge 30i*): the connector type `tasks.trello` implements `tasks.tracker@1` on Trello's REST API with an API key and token, and passes `trackertest.Run` against a cassette. It is listed with the other adapter types in `wiring/tasks.go`.
- **What later parts must do because of it:**
  - A tracker type with no versions or idempotency keys makes its own: a card's version is its `dateLastActivity`, a write given a version reads the card first, and our key lives in the text as a hidden Markdown reference (`[axiom-task]: #<key>`). Asana (30j) does the same.
  - `trellosim` is a small Trello API in memory, written from the API reference; cassettes are written from it (`TRELLO_CASSETTE=write`) and are byte for byte repeatable. Recording from a real board (`TRACKER_RECORD=1`) waits for Dec 15.
  - The sync keeps `outside.synced` (what both sides held when it last wrote), so a task changed here after the sync's own write is still pushed (fix to 30h).
