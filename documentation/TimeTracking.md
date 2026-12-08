# Time tracking

The `timetrack` library app (`backend/features/timetrack`, forge 47c) keeps the time people spend on tasks and other work. It is seeded and installed in every tenant at start by its wiring hook (`wiring/timetrack.go`, `timetrack.SeedApp`), as People is.

## Built in forge 47c-1

Built 2026-12-08.

### Records

| Type | What it holds | Access |
|---|---|---|
| `timeEntry` | `user`, `title`, the subject worked on (`subjectEntity`, `subjectId`; empty for other work), `project`, `start`, `end` (empty while the timer runs), `minutes`, `billable`, `note`, `source` (`timer`, `manual` or `block`, with `block` the planned block's event id), `week` (the Monday, UTC, of its start) and `state` (`open`, `submitted`, `approved`). Indexes `byUser` (user, start), `bySubject`, `byWeek` | A person reads their own; changes their own while `state` is `open`; a Time manager (or the tenant's Owner) reads and changes everyone's |
| `timeTimer` | A person's timer, its id their user id: `entry` (the running entry's id, empty when stopped), `title`, `startedAt` | Their own; a Time manager reads all |
| `timeWeek` | A person's timesheet, id `<user>_<Monday>`: `state`, `minutes`, `submittedAt`, `approvedBy`, `approvedAt`, `note`. Its commands come in 47c-2 | A person reads and makes their own; only a Time manager changes one |

### Commands

- **`timetrack.start {title, entity?, id?, project?, note?, billable?}`**, its target the caller's user id (`timeTimer`): ends the entry running (its `end` and `minutes` set), makes a new `timer` entry, and points the timer at it, in one commit. Starting the subject already running commits nothing. Since the commit expects the timer as read, **two devices starting at once leave one running entry**: the second is decided again against the first's timer and ends its entry.
- **`timetrack.stop {note?}`**: ends the running entry and clears the timer; `no_timer` when none runs.
- **`timetrack.log {title, start, end? | minutes?, entity?, id?, project?, note?, billable?, source?, block?}`**, its target the new entry's id: start and end are RFC 3339 instants, stored in UTC; an entry is 1 minute to 24 hours; `source: block` needs `block`.

Entries may also be edited with `record.update` within the row rules. The commands' manifest action is `entity:timeEntry.create`.

### Roles and settings

*Time manager* (`manager`, the installer role) reads and changes everything; *Member* (`member`, `members: true`) is held by every member without a grant and tracks their own time. The settings section `app.timetrack` holds `approval` (whether submitted timesheets wait for a manager, off) and `maxHours` (the longest a timer may run, 10), both read from 47c-2.

### Tools

`timetrack.startTimer`, `timetrack.stopTimer`, `timetrack.logTime` (a new id per call) and `timetrack.summary {from?, to?, group?}`: the caller's minutes and hours per subject, day or project over UTC days (this week by default), the total and the entry running now.

### Tests

`go test ./features/timetrack`: `TestTimer` (one running entry, same subject twice, stop, refusals, others' time hidden, the manager reading it), `TestTwoDevicesStartOneTimer` (four starts at once leave one running entry and four entries), `TestLog` (minutes, end, week, refusals, submitted entries refused with `row_rule`) and `TestTools`.
