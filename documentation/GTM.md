# Go to market

The go-to-market library app (forge iteration 62, `forge/documentation/plans/062-GoToMarket.md`): who the business sells to and how. Foundation holds the `gtm` library app: entity types, roles, command and tool graphs. Forge seeds it into every tenant right after `crm`, which it requires, and holds the *Go to market* app's pages (62a-2).

## Built in forge 62a-1: the `gtm` library app

`features/gtm/app` (`gtmapp`, app id `gtm`) is laid out as the CRM's library app is: `files/app.json`, `files/entities/*.json` and `files/graphs/*.json`, embedded as `gtmapp.Files` and given as an export document by `gtmapp.Document()`. Forge's `starter.LoadApps` loads it after `crmapp.Files`. It requires `crm` (a segment's ideal customer profile is a CRM saved view) and names `tasks` as an optional app. `TestDocument` checks that every manifest part has a file and every graph is used.

- **Entity types** (owner `app:gtm`; every type but the plan has a required `plan` relation and a `by_plan` index):
  - *Plan* (`gtmPlan`): `name`, `period`, `status` (`draft`, `active`, `archived`), `owner`, `summary`, `positioningPage` and `messagingPage` (workbench links to Docs pages).
  - *Segment* (`gtmSegment`): `name`, `description`, `icp` (a `crmSavedView`), `pains` and `triggers` (markdown).
  - *Persona* (`gtmPersona`): `segment`, `name`, `role`, `goals`, `objections`.
  - *Offer* (`gtmOffer`): `name`, `price` (money in USD), `stripePrice` (text until billing links it), `value`.
  - *Channel* (`gtmChannel`): `name`, `kind` (`outbound`, `email`, `social`, `search`, `paid`, `events`, `partners`, `community`), `owner`, `notes`.
  - *Competitor* (`gtmCompetitor`): `name`, `website`, `battlecardPage`, `strengths`, `weaknesses`.
  - *Goal* (`gtmGoal`): `name` (the metric), `target`, `period`, and what measures it: `measure` (`count` or `sum`), `entity`, `where`, `filter`, `field`.
  - *Budget line* (`gtmBudgetLine`): `name`, `channel`, `campaign`, `amount`, `period`.
  - *Campaign* (`gtmCampaign`): `name`, `channel`, `goal`, `status` (`idea`, `planned`, `active`, `done`, `cancelled`), `position` (rank scoped by status, for a board), `start`, `end`, `budget`, `utm`, `segments` (to-many), `owner`. Later go-to-market parts hang their work on it.
  - *Decision* (`gtmDecision`): `question`, `choice`, `decidedBy`, `decidedAt`.
- **Roles**: *Marketer* (the installer's) holds every action on every type; *GTM viewer* holds `read` on every type only. The types have no row rules: the roles decide, and the fence keeps the records from tenant Editors.
- **Commands** (installed as `gtm.<type>`):
  - `plan.draft {name, period?, summary?, segments?, personas?, offers?, channels?, competitors?, goals?, decisions?}` makes a draft plan at the target id with all its records in one commit, at most 12 of each. Each record's id is the plan's with a suffix (`<plan>-seg0`, `-per0`, `-off0`, `-chn0`, `-cmp0`, `-goal0`, `-dec0`), and a persona names its segment by name. Decisions are made as decided by the sender, now.
  - `plan.adopt` makes a draft plan active.
  - `plan.discard` deletes a draft plan and every record that names it, those added after the draft too, in one commit. Record writes are not ops, so this is how a proposal is undone whole.
- **Tools** (`gtm.<name>`, read as the caller):
  - `describePlan {plan?}`: the plan and every list of its records, without bookkeeping fields but `_id`; the newest active plan, else the newest, when none is named.
  - `findCampaign {utm?, name?}`: by UTM code or part of the name, with channel and goal expanded.
  - `segmentCount {segment}`: counts the records of the segment's saved view (`records.aggregate` over its `entity`, `where` and `filter`), refused for a reader who may not read the CRM.
  - `metrics {plan}`: each goal's value over the records its reader may read (a quiet *Query*, at most 5000 records), with `readable`, `progress` (percent of the target) and a `note` such as `you may not read crmDeal`.
  - `draftPlan` (write) sends `gtm.plan.draft` with a new id; `discardDraft {plan}` (write) sends `gtm.plan.discard`.
- **Tests**: Forge's `starter/crm` fixture runs `TestGTMRoles`, `TestGTMDiscard` and `TestGTMGoalProgress`.

## Built in forge 62a-3: the 🧭 GTM strategist
- **The mode**: `features/gtm/mode` (`gtmmode`) registers the editable built-in graph `gtmStrategist` (kind `mode`, `strategist.json`) and its `chat.mode`: label *GTM strategist*, icon 🧭, chosen in the Go to market app's tabs (`app:gtmapp:*`, `app:gtm:*`) and offered everywhere. `wiring/gtm.go` contributes it in both serves.
- **What it does**: it gathers the workbench and RAG context and offers the `gtm` app's tools (`gtm.describePlan`, `gtm.findCampaign`, `gtm.segmentCount`, `gtm.metrics`, `gtm.draftPlan`, `gtm.discardDraft`; the node `toolList`). Its instructions (the node `instructions`) have it read the plans there are, interview the owner in rounds of at most three questions (the offer and price, who buys and who decides, why now, what they use today and its cost, how buyers hear of tools, one result that would show the plan works), then propose the whole plan with one `gtm.draftPlan` call. A change is a discard and a new whole proposal; *take it back* is `gtm.discardDraft`. Prices are decimals in US dollars, and goals count CRM records with a `where`.
- **Tests**: `go test ./features/gtm/mode` resolves the graph and checks the mode's registration. Forge's golden test `gtm-strategist.json` plays an interview, the draft and its discard on the stub model.
