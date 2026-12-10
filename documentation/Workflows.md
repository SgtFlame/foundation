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
