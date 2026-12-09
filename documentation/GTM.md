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

## Built in forge 62m-2c: the living plan page

- **`gtm.planPage {plan, volume}`** (the function graph `fn-gtm-planPage`, a write tool of the app) makes a plan's living page in Docs once: *Plan: <name>* in the Volume named, from Markdown with *Where it stands* (the plan's summary, as the strategist wrote it), *Launch order* (a bound table of the plan's campaigns in their order, with status, dates and owner), *Decisions* (a bound table of `gtmDecision`), *Start now* (the next five planned campaigns by start), *Links* (the positioning and messaging pages) and *Still open*. It then sets a page keeper (*Plan keeper*, owning *Where it stands*, *Links* and *Still open*, suggesting, daily at 8, with the plan's records as sources and instructions for each section) and stores the page on the plan's new `planPage` field. Called again, it gives the page it made. It refuses a missing plan or Volume.
- **The *Plan reader* role** (`planReader`, an app role with an agent warning) reads one plan and the records that name it. The trigger `onPlanPage` grants it to the page's keeper on the plan when `planPage` is set, as the app, so the keeper reads the plan without a person's grant.
- **The strategist** offers `gtm.planPage` and makes the page when asked, asking which Volume when not told.
- Tests: Forge's golden test `gtm-living-plan.json` (the strategist makes the page and its keeper once, and a second call makes nothing more).

## Built in forge 62h-1a: content items and social posts

- **Types.** `gtmContentItem` (a post, thread, newsletter, article or video on the plan's calendar: `title`, `kind`, `status` (`idea`, `proposed`, `draft`, `approved`, `scheduled`, `published`, `cancelled`), a `rank` `position` per status, `date` as a UTC `dateTime`, `campaign`, `channel`, `company` (a `crmCompany`, empty for the business's own marketing), `owner`, a `markdown` `body`, an article's Docs `page`, the proposal `batch` and the published `url`) and `gtmSocialPost` (an item's text for one network: `item`, `network` (`bluesky`, `mastodon`, `linkedin`, `x`), `text`, `images` (a list of Volume files), `status`, `scheduledAt`, `company`, `batch`, `url`). Both carry `plan`, so the Marketer, GTM viewer and Plan reader roles reach them as the plan's other records.
- **Proposals.** `gtm.content.propose` (target: the batch's id, which is also its first item's; the others are `<batch>-<n>`, an item's post `<item>-<network>`) makes up to 20 proposed items with their posts in one commit; `gtm.content.approve` makes an item and its posts `scheduled` at its date, or `approved` without one; `gtm.content.discard` deletes the batch's items still proposed with their posts, keeping those already approved or reworked. Record writes are not ops, so a batch is taken back whole this way, as a draft plan is.
- **Tools.** `gtm.contentCalendar {plan, from, to, company?}` (the items in a UTC range, oldest first, each with its posts; `company` a client's id, `own`, or empty for all) and `gtm.proposeContent {plan, company?, items}` (sends `content.propose` with a new batch id and gives it).
- Tests: Forge's `starter/crm` `TestGTMContent`.
- Changed in forge 62h-1b: `gtmContentItem.color`, a formula giving the theme colour the content calendar draws an item in by its kind.

## Built in forge 62h-1c: the 🖋️ Content writer

- **The mode** (`gtmmode`, `contentwriter.json`, id `gtmContentWriter`, the plan's content agent): an editable built-in mode graph like the strategist's, chosen on the Go to market app's content calendar and content item tabs (`app:gtmapp:content`, `app:gtmapp:item`; its order is before the strategist's, whose `app:gtmapp:*` would otherwise be chosen there first) and offered in the app's other tabs. It reads the plan (`gtm.describePlan`) and the weeks' calendar (`gtm.contentCalendar`), the messaging and social media strategy pages (`docs.read`, `docs.search`), and proposes posts, threads, newsletters, articles and video scripts as one batch with `gtm.proposeContent`, each with its text per network within the network's length; it takes a batch back with the new tool `gtm.discardContent {batch}`, and makes an approved article a Docs page (`docs.createPage`) and a draft pull request on a Hugo site (`docs.publishHugo`). It never publishes.
- **Why a mode, not a job**: every proposal is reviewed by a person anyway, and a mode needs no agent record or grants; a scheduled content agent can follow when 62h-2 publishes.
- Tests: `go test ./features/gtm/mode`; Forge's golden test `gtm-content-writer.json`.

## Built in forge 62h-2c: scheduled posts publish

- **Fields.** `gtmSocialPost` gains `connection` (a `social.publishing@1` connection: the account it is published through), `needsApproval`, `alts` (each image's alt text, in order), `postId` (what `post.create` returned, kept whole), `publishedAt`, `problem` (why it failed or is held), the counts `likes`, `reposts`, `replies`, `impressions`, `clicks` with `metricsAt`, the status `held`, and the index `by_status`.
- **Commands.** `gtm.post.schedule {at?, connection?, needsApproval?}` sets a post `scheduled` at `at` (else its `scheduledAt`) through its connection, refused for a proposal, a published post, or one with no time, no connection or no text, and enqueues `gtm-publishPost` at that time with the job id `gtm-pub-<post>-<unix time>`, so scheduling it again at the same moment enqueues nothing more; `gtm.post.unschedule` makes a scheduled, held or failed post `approved` again. `gtm.content.approve` enqueues the job for each post it schedules that has a connection.
- **Publishing** (`gtm-publishPost`, a job run as the person who scheduled it): does nothing unless the post is still scheduled at that time; when `needsApproval`, asks `approvals.gate` and holds the post (`held`, with the reason) unless its latest request is approved; reads its images from their Volumes with *Images for a post* (`social.images`, `features/social/nodes`: the run's principal must read the Volume; PNG, JPEG, GIF or WebP up to 16 MB, as base64 with the alt text); calls `post.create` under the key `gtm-<post>`, so a retry or a restart publishes once; a refusal makes it `failed` with the network's reason. Published, it keeps `postId`, `url` and `publishedAt`, and its item becomes `published`.
- **Metrics.** The trigger `onMetricsHour` runs hourly as the app and reads `post.metrics` for the posts published in the last 30 days through each post's connection (an app may use a connection its own record holds), writing the counts and `metricsAt`.
- `requires.optionalApps` now names `approvals`.
- Tests: Forge's `starter/crm` `TestGTMPublish` (against the Social test server); `go test ./features/social/nodes`.

## Changed in forge 66d-3: client accounts

`clients` is among the app's optional apps: the publish job (`gtm-publishPost`) asks the clients app's account gate (`fn-clients-accountGate`) right before publishing, and a post whose connection is another client's account (or a client's account, for a post of no client) fails with the reason ([Clients.md](Clients.md) › *Changed in forge 66d-3*). Without the clients app every post passes.

## Built in forge 62b-1: audiences and consent

- **Types.** `gtmProfile` (id the CRM contact's): the lifecycle `stage` (subscriber, lead, qualified, opportunity, customer, churned) with `stageAt`, the lead `source`, first and last touch with their times, `score`, `fit` and `fitReason`. `gtmTopic`: something people subscribe to, with its consent text `shown`, `doubleOptIn` (on by default) and `status` (active or retired). `gtmConsent`: one piece of evidence, never changed or deleted (its access rule refuses `update` and `delete` to everyone): contact, topic, `state` (granted, withdrawn, pending), `basis` (consent, or legitimateInterest, which never counts for a topic's bulk email), `how`, `source`, the words `shown`, `at`, `by`. `gtmSuppression`: a lowercased address or a domain with its reason (unsubscribed, bounced, complained, manual).
- **Consent is read when it is asked.** A contact's consent for a topic is its latest `gtmConsent` with basis consent; nothing keeps a copy. `gtm.mayEmail {contact, topic}` gives `{ok, reason, email, consent}`: the contact has an address, its latest consent is granted, and neither its address nor its domain is suppressed. `gtm.segmentCount` takes an optional `topic` and gives `consented` for a contacts view (over at most 5000 contacts).
- **Commands.** `gtm.consent.record` (target the new consent's id; the topic's consent text when none is given; refused for a missing contact or topic, an unknown state or basis, or a grant of a retired topic), `gtm.suppress` (target a new id; the value lowercased and trimmed, `@` makes an address; refused when malformed or already suppressed), `gtm.profile.stage {stage, source?, force?}` (target the contact's id; makes the profile when missing; only forward, and backwards or `churned` only with `force`). Tool `gtm.addConsent` sends `consent.record` with a new id.
- **Lifecycle triggers**, as the app: `onContact` makes a new contact's profile (a `subscriber` when its source is `newsletter`, else a `lead`); `onDealStage` makes a deal's contacts `opportunity` on an open stage and `customer` on a won one, never backwards. The app reads contacts, deals and stages through the role `lifecycleKeeper`, which only the app holds; a Marketer still needs a CRM role to read contacts, and so to record their consent.
- Tests: Forge's `starter/crm` `TestGTMConsent`.

## Built in forge 62b-2: sign-ups and the preference centre

- **Sign-up forms.** `gtmTopic` gains `forms` (the forms whose submissions subscribe), `consentField` (a form field that must be ticked; empty means every submission), `connection` (an outgoing `mail.transport@1` connection) and `from`. The trigger `onFormSubmission` (as the app, which reads submissions through `lifecycleKeeper`; `forms` is among the optional apps, and Forge's starter seeds forms before gtm) records, for each active topic naming the form, the consent of the CRM contact the submission made: `pending` when the topic asks for double opt-in, else `granted`, `how: form`, with the topic's consent text. A pending sign-up gets an email with its confirm link through the topic's connection.
- **Signed links** (`features/gtm/prefs`): `p<tenant>_<contact>_<expiry>_<signature>`, an HMAC-SHA256 with the tenant's key in its JetStream (bucket `gtm_keys_<tenant>`), working for a year (`gtmprefs.TTL`) and only for that contact; `gtmprefs.Make`/`Parse` refuse forged, edited, expired and malformed tokens. The node *Preferences link* (`gtm.preferencesLink {contact, topic?}`) gives the address at the forms' public address, or with a topic the confirm link.
- **The preference centre** at `/prefs/<token>` (outside `/api/v1`, `wiring.Feature.Routes`): the contact's topics with their state, *Save my choices* and *Unsubscribe from everything*; `/prefs/<token>/confirm/<topic>` shows a Confirm button (a GET changes nothing, since mail scanners open links) and its POST grants the topic; `POST /prefs/<token>/unsubscribe` is RFC 8058's one-click unsubscribe. Every change is a new consent through `gtm.consent.record` as the app (`how: preferences` or `confirmation`); unsubscribing from everything withdraws every topic and suppresses the address (`unsubscribed`), and subscribing again lifts that suppression only (never a bounce, complaint or a Marketer's).
- Tests: `go test ./features/gtm/prefs` (tokens); Forge's `starter/crm` `TestGTMPreferences`.

## Built in forge 62b-3: audiences, segments and a contact's marketing

- **Segment rules.** `gtmSegment` gains `rules` (json: `stages`, `minScore`, `source`, `topic`) beside its contacts view (`icp`); a segment is its view's contacts narrowed by the rules, kept on the record so everyone looking follows one edit.
- **Queries**, all as the viewer and following the records they read: `gtm.contactMarketing {contact}` (a contact's profile, whether its address or domain is suppressed, and each active topic with its latest consent and whether marketing email may go to it now); `gtm.segmentMatches {segment}` (`count`, `consented` for the rules' topic or -1, `capped` past 5000 contacts, a `sample` of 10, or a `problem`); `gtm.topicCounts` (per topic the contacts whose latest consent is granted, pending and withdrawn, and `reachable`: granted and not suppressed).
- Forge's Go to market app draws them as its Audiences page, the Segment builder and the CRM contact page's Marketing panel.
- Tests: Forge's `starter/crm` `TestGTMAudiencesApp`.
