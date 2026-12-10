# Workflows

The `workflows` library app (forge iteration 50): a trigger followed by steps that run Axiom's own tools, kept as records and interpreted by the app's graphs, so nothing is generated or deployed. Forge's *Workflows* app draws it (the simple view, 50b; the canvas, 50c). The plan is Forge's `documentation/plans/050-Workflows.md`.

## Built in forge 50a-1

**The app** (`features/workflows/app`, `workflowsapp.Files`, seeded by Forge's starter after `dashboards`): three entity types.

- `wfWorkflow` (name, description, `status` draft or published, `active`, `version`, `published`, `publishedAt`, `publishedBy`, `triggerKind`/`triggerKey` (index `by_trigger`), `roles`, `granted`, `vars`, `retries` (2), `maxRunsPerHour` (500), `principal`). **Each workflow is an agent**: its id must be a number (a new record id), and its steps run as it (50a-2), held to the app roles it was given.
- `wfNode` (workflow, `name` unique in the workflow, `kind` trigger or step, `action`, `params`, `retries`, `notes`, `x`, `y`, `sample`). The trigger is `<workflow>-t`. An action is a built-in step (`wf.set`, `wf.filter`, `wf.if`, `wf.delay`, `wf.stop`, `wf.noop`), a trigger kind (`trigger.manual`; more in 50a-3) or a server tool by name (`crm.findContact`).
- `wfConnection` (workflow, `from`, `output` (0 the main output, IF's true; 1 IF's false), `to`, `label`).

Steps and connections are their own records, so two people editing two steps never collide. Change a step's parameters, name or place with `record.update`; change the structure only with the commands:

| Command | What it does |
|---|---|
| `workflows.workflow.create {name, description?, trigger?}` | the workflow (target: a new numeric id) as a draft with its trigger step, in one commit |
| `workflows.step.insert {after, output?, action, name?, params?}` | a step after a step: what followed that output now follows the new step; a name already used gets a number, since later steps read outputs by name |
| `workflows.node.remove` | a step and its connections, joining what led into it to what followed its main output; never the trigger |
| `workflows.connect {from, output?, to}` | a connection between two steps of one workflow; never into the trigger, to itself or twice |
| `workflows.workflow.publish {active?}` | checks the workflow (one trigger, every step runs something, names differ, no connection to a gone step; every problem named) and snapshots trigger, steps and connections into `published` as the next `version`, which runs read, so editing the draft never changes a run in flight |

Roles: *Workflow builder* (installer; every action on the three types) and *Workflow viewer* (reads them). Tools: `workflows.list`, `workflows.describe` (by id or a part of the name), `workflows.steps` (the step catalog, narrowed by `search`), and `workflows.publish {workflow, active?}`, which publishes and then gives the workflow's agent the roles its `roles` list names (`<app>:<role>`, such as `crm:rep`) and takes back those taken off the list, **as the caller**, through *Grant role*/*Revoke role*: granting needs `grant.write` and every permission of the role, so no workflow does more than its publisher could give it, and every role that could not be given is named in `problems`. `granted` keeps what its agent holds.

**Nodes** (`features/workflows/nodes`, wired from `wiring/workflows.go`):

- *Expand parameters* (`workflows.expand`): fills a step's parameters for one item. Every `{{ expression }}` in a string is evaluated (expr-lang) over `$json` (the item), `$trigger`, `$node["Name"].json`, `$now`, `$today` and `$vars`, with the language's functions and `addDays`, `addHours`, `formatDate` (`YYYY`, `MM`, `DD`, `HH`, `mm`, `ss`, `MMMM`, `dddd`), `slug`, `firstName`, `pluck` and `default` (`workflows.Functions`). A string that is one expression keeps the value's type; an expression that fails keeps its text and is listed in `problems` with its path. The logic is `workflows.Expand`.
- *Step catalog* (`workflows.steps`): the built-in steps (`workflows.Builtins`), then the installed apps' tools and the record writes the run's principal may run, by app, leaving out building, definition and access tools (`workflows.Catalog`); the triggers (`workflows.Triggers`); the functions.

*Grant role* also takes another app's role as `<app>:<role>` (`authz/nodes`).

## Built in forge 50a-2

**Runs.** Two more entity types:

- `wfExecution` (a run: `workflow`, `version`, `snapshot` (a copy of the published version, so a later publish never changes a run), `status` running, succeeded, failed, cancelled or skipped, `mode` manual, trigger, replay or test, `trigger` (the data that started it, `$trigger`), `startNode`, `startItems`, `open` (steps enqueued and not settled), `steps` (settled), `startedAt`, `finishedAt`, `startedBy`, `error`, `failedStep`, `replayOf`).
- `wfStep` (a step as it ran: `execution`, `node`, `name`, `action`, `attempt`, `status`, `input` (its items), `output` (a list of items per output), `error`, `startedAt`, `finishedAt`). Its id is `<run>-<hash of the step that led to it>` (`workflows.StepID`), the id of its job too.

How a run goes:

1. `workflows.execution.start {workflow, trigger?, mode?, from?: {node, items}, replayOf?}` makes the run from the workflow's published version (refused for a draft). The run's id must be a record id.
2. The app's trigger `onExecution` enqueues the first step, as the app: the job `workflows-runStep` with the id `<run>-start`.
3. `workflows-runStep` (as the app) reads the run and does nothing when the run has ended or the step is settled. *Prepare step* (`workflows.prepare`) fills the parameters once per item (over `$node`, the earlier steps' last outputs by name, `workflows.Outputs`) and runs a built-in step or the trigger at once (`workflows.RunBuiltin`: Set fields, Filter, IF's two outputs, Delay 1 to 43 200 minutes, Stop and fail, Do nothing). A tool's step calls `fn-workflows-callTool` through *Call graph* **as the workflow's agent**, once per item, with *Call tool*'s new `key` `<step>-<item>`.
4. A failing tool (or one whose result holds an `error`, as manifest tools answer) fails the job retryably while its attempt is within the step's `retries` (else the workflow's, else 2; at most 5). Then the step fails the run.
5. `workflows.execution.stepDone {step, next, delayMinutes?}` settles the step in one commit: it makes the `wfStep`, enqueues each following step (*Next steps*, `workflows.next`, ids from the step leading there; after the delay a Delay step asked for) and keeps `open`. The run fails at a failed step and succeeds when `open` reaches 0. It is refused for a step already settled or an ended run, so a job run again settles once.

`workflows.execution.cancel` ends a running run; its enqueued steps then do nothing. Tools: `workflows.run {workflow, data?}` (gives the run's id), `workflows.runs {workflow, limit?}` or `{run}` (a run with its steps), and `workflows.replay {step}` (a new run of the current version from that step with the items it got).

**Idempotent tool calls.** `tools.Call.Key` (and *Call tool*'s `key` input) makes a command tool send its command as `tool-<key>`, so a call made again within JetStream's duplicate window commits once. A manifest tool's own graph is responsible for its own idempotency.
