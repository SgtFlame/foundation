# Assignments

Long-running work given to an agent: the asker's goal, where the agent reports, its plan, its journal of turns with every model and tool call, what it waits on, and its budget. Planned in forge's `documentation/plans/049-AgentAssignments.md`; built in parts.

## Built in forge 49a-1

`features/assignments` is the `assignments` library app (`assignments.Files`, `Document`, `SeedApp`), seeded in every tenant by `wiring/assignments.go`. It is generic over agent types: an assignment names an agent by its entity type and record (`agentEntity`, `agent`), as the Agents app does.

**Entity types** (owner `app:assignments`):

| Type | What it holds |
|---|---|
| `asgAssignment` | the goal, the agent, who asked (`askedBy`) and who follows, the home it reports to (`home`, `homeLink`), its parent, root and depth (for sub-assignments), `status` (`planning`, `working`, `waiting`, `paused`, `done`, `failed`, `cancelled`), the budget (`budgetUsd`, `budgetTurns`, `until`) and what it spent, `autonomy`, pending steer notes, summary, result and error |
| `asgStep` | its plan, ordered by `rank` within the assignment, each `todo`, `doing`, `done` or `skipped`, done by the agent, a sub-assignment or a person |
| `asgWait` | what a turn waits on (a time, a child, a person's answer, a record), with its deadline; no five-minute limit |
| `asgEntry` | the journal: turns (with decision, calls, tokens, cost, run and job), steer notes, answers, notes, children's reports and the app's own lines |
| `asgCall` | each model or tool call of a turn in full (system prompt, messages, tools, reply, reasoning; tool name, arguments, output, approval), so a person sees what the agent did while it runs and after |

People change assignments and their plans only through the app's commands (`access.commands`); turns, waits, status and spending are written by the app alone.

**Commands**: `assignments.create {goal, agentEntity, agent, title?, home?, followers?, autonomy?, budget?: {costUsd, turns, days}}` (refused for anything but a person, an agent the caller cannot read, or a budget over the `maxUsd`/`maxTurns`/`maxDays` ceilings; autonomy is `propose` when asked or when the agent's own autonomy is `propose` or `suggest`), `steer {text}`, `answer {text?, choice?}`, `pause`, `resume` (refused while the budget is spent or the deadline passed), `cancel`, `setBudget`, and `step.add|update|move|remove` for the plan. Each writes a journal entry; steer notes and answers count as `pendingSteers` for the next turn. Only the asker and managers steer or change an assignment, and nothing changes an ended one.

**Roles**: `manager` (installer; every assignment), `member` (every member, keeping to their own by the rules), and `asker`, `follower` and `assignee`, granted per assignment by the `onAssignment` trigger as the app (the assignee being the agent, which so reads its own assignment, plan and journal).

**Settings** (`app.assignments`): `defaultUsd` 3, `defaultTurns` 50, `defaultDays` 7, ceilings `maxUsd` 50, `maxTurns` 500, `maxDays` 90, and for later parts `maxDepth` 3, `maxChildren` 10, `maxActive` 5, `standingUsdPerDay` 1.

## Built in forge 49a-2

**Turns.** An assignment's agent works in turns, each a run of the `assignments-turn` job (`server.action`) **as the agent** (`as` the assignment's agent, on behalf of the asker), keyed `asg-<id>` so one assignment's turns run one at a time, with the id `asg-<id>-t<n>` so each turn runs once. The job reads the assignment as the agent (failing retryably until the `onAssignment` trigger has given the agent its `assignee` role), does nothing unless turn *n* is the next and the assignment is ready (`planning`, `working`, or `waiting` and woken by a steer note, an answer or the wait's timeout), pauses it with `turn.stop {why: budget|deadline}` when its budget is spent or its deadline passed, else sends `turn.start {turn}`, gathers the facts and runs **`assignments-turnAgent`**, an editable built-in agent graph (system prompt and prompt as Go templates over the facts, the Agent node as the agent, `reach` the assignment), and ends with `turn.end` carrying the reply, calls, model, tokens and cost.

The **facts** a turn works from: `{title, goal, turn, summary, budget, woke: {kind, question, timedOut}, steers, plan, recent, notes}`: steer notes and answers since the last turn first (as data, never as new rules), then the plan, the running summary, the last turn's notes and the last five turns. `woke` is read from the wait the last turn ended in (`<id>-w<n-1>`) once it is met.

**The turn commands**, sent only by the agent: `turn.start` (refused unless the sender is its agent and the turn is ready; writes the turn's journal entry `<id>-t<n>`, marks the wait it wakes from met, setting `timedOut` when nothing came), `turn.end` (adds the cost and the turn to what it spent, writes the entry's `decision`, `text`, `calls`, tokens and cost, moves the status by what the turn decided: `done`, `failed`, `waiting` or `working`, pausing when the budget is spent; an assignment paused or cancelled during the turn stays so, a paused one resuming to what the turn decided), `turn.stop`, and the agent's own `agent.note {text, summary?}`, `agent.wait {for: time|message|answer, minutes?, until?, question?, choices?}`, `agent.finish {result}` and `agent.fail {reason}`, which the turn's decision is made of. `turn.end` enqueues the next turn as the agent: at once when working, at the wait's timeout when waiting.

**Durable waits** have no ceiling but the assignment's deadline: a wait is an `asgWait` (`<id>-w<n>`; an answer is kind `approval` with its `question` and `choices`, and a `question` journal entry) and the turn ends; nothing sleeps. The next turn's job is scheduled at the timeout, and `steer`, `answer`, `resume` and `setBudget` enqueue a wake (`asg-<id>-wake-<entry>`) for a waiting or paused assignment, which the next-turn gate turns into a turn or into nothing.

**The agent's tools** (the manifest's, run as the agent and confined to its assignment by the run's reach): `assignments.addStep {text, after?}` (a step `<id>-s<new id>`), `updateStep {id, text?, status?, note?}`, `note`, `wait`, `finish` and `fail`. `assignments-turnAgent` offers them with `time.now`, `web.search`, `kb.search`, `records.query` and `entity.describe`; edit its *Tools* include list to give agents more.

The `assignee` role reaches the assignment's steps, waits, journal and calls through row rules (`principal.hasRole('assignee', record.assignment)`), since a grant on one record reaches another type only through its role's row rule for it. The *May use agent* node (`authz.mayUseAgent`) tells a command whether its sender may run an agent, so `create` refuses one it may not before enqueueing work as it.

## Built in forge 49a-3

**The transcript.** Every model call and tool call of a turn is kept whole as an `asgCall` record `<id>-t<n>-c<seq>`, in the order it ended: `assignments-turnAgent` gives its Agent node the recorder `fn-assignments-recordCall` with the context `{assignment, turn}` (`Tools.md` › *Changed in forge 49a-3*), which sends each call by `assignments.turn.call {turn, call}` as the agent (refused unless the sender is its agent and turn *n* is running; `asgCall`'s `access.commands`). A model call keeps its model, the system prompt and the tools offered (on the turn's first call), the messages new since the last call (the prompt, then the tool results), the reply, the tool calls it asked for (in `args`), its status, tokens, cost, start and duration; a tool call its name, arguments, result (cut as the tools section says), status, approval and error. Reasoning summaries wait for providers to give them. `assignments.transcript {assignment, turn?}` (`qry-assignments-transcript`) is the live list in order, read as the viewer, so whoever may read the assignment reads its transcript and nobody else does.

**Live.** While a turn runs, the recorder publishes the model call under way on the app's ephemeral topic `live`, keyed by the assignment (`eph.<tenant>.assignments.live.<id>`): `{turn, step, text, running}`, the text so far (its last 8 KB) and the tool calls running, at most every 0.4 s, lasting a minute. Follow it with the `live.ephemeral` query or *Subscribe to signals*; *Publish* now runs in function graphs too.

**Long turns.** A turn's job asks for an hour's run time (*Enqueue job*'s `wallSeconds`, `Jobs.md` › *Changed in forge 49a-3*), and *Wait* inside a run is bounded only by the run's wall (`Cognition.md` › *Changed in forge 49a-3*).

Not built yet: sub-assignments, boards, homes in Nexus, workers in containers (see the plan's slices).
