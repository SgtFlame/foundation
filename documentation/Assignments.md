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

Not built yet: turns (49a-2), live transcripts (49a-3), sub-assignments, boards, homes in Nexus, workers in containers (see the plan's slices).
