# Clients

The clients library app (forge iteration 66, `forge/documentation/plans/066-ClientWork.md`): one freelancer or studio serving many clients from their own tenant. Their clients do not use Axiom. Foundation holds the `clients` library app: entity types, roles, command, trigger and tool graphs. Forge seeds it into every tenant right after `gtm` and holds the *Clients* app's pages (66a-2).

## Built in forge 66a-1: the `clients` library app

`features/clients/app` (`clientsapp`, app id `clients`) is laid out as `gtm`'s is: `files/app.json`, `files/entities/*.json` and `files/graphs/*.json`, embedded as `clientsapp.Files` and given as an export document by `clientsapp.Document()`. Forge's `starter.LoadApps` loads it after `gtmapp.Files`. It requires `crm` and `gtm` and names `tasks`, `docs` and `nexus` as optional apps. Its manifest lists the CRM's `crmCompany`, `crmContact`, `crmDeal`, `crmStage` and `crmPipeline` and gtm's `gtmContentItem` beside its own types, because its *Client manager* role reads them (forge 40f: a role may name a required app's types only when the app uses them).

- **Entity types** (owner `app:clients`):
  - *Client* (`cwClient`): its id is its company's, so a company is a client once. Fields: `name` (title), `company` (`crmCompany`), `status` (`proposed`, `onboarding`, `active`, `paused`, `ended`), `deal` (the won `crmDeal`), `approvers` (`crmContact`, to-many), `owner`, `project` (a Tasks project's id), `home` (a Docs page's id), `space` (a Nexus space's id), `notes`, `startedAt`, `endedAt`. The ids of optional apps' records are text, since a relation needs its type.
  - *Retainer line* (`cwRetainer`, id `<client>-<kind>`): `client`, `kind` (`post`, `article`, `newsletter`, `video`, `other`), `perMonth`, `from`, `until`.
- **Roles**: *Client manager* (the installer's) holds every action on both types and reads the CRM types above and `gtmContentItem`. *Client contributor* is granted on one client (`authz.RecordResource`) and reads that client and its retainer lines (row rules `principal.hasRole('contributor', …)` on `_id` and `client`). The app's principal holds both, so its trigger reads deals, stages and companies.
- **Commands** (installed as `clients.<type>`):
  - `client.propose {name, deal?, owner?}` makes a proposed client at the target company's id; refused when the company is a client already.
  - `client.make {name, approvers?, owner?, notes?, startedAt?, retainer?: [{kind, perMonth}]}` makes the client (status `onboarding`, owner the sender when left out) and a retainer line per kind in one commit, or takes a proposal; refused when it is a client already, for a kind named twice, or for a line without a positive `perMonth`.
- **The query `clients.progress {month?, client?}`** (a `data.query` graph, read as the viewer) gives `{month, clients}` in `list`'s shape, live: it runs again when a client, retainer line or content item changes. It is the progress 066a called a projection (`clients.progress`): an app's projector folds only its own types, and done content is gtm's.
- **The trigger `onDealWon`** (`records.onChanged` on `crmDeal`, as the app): when a deal on the pipeline `client-work` moves to a stage whose `category` is `won`, it sends `clients.client.propose` at the deal's company and notifies the deal's owner, keyed `clients:<company>:proposed`. A second won deal for the same company is refused by the command, so it notifies once.
- **Tools** (`clients.<name>`):
  - `list {month?, ended?}` and `describe {client, month?}` read as the caller. They count a month (`YYYY-MM`, this month in UTC when left out) of each client's content items (`gtmContentItem` by `company` and `date`, a quiet *Query*): per retainer line, `planned` is every item of its kind that is not cancelled (a thread counts as a post, a kind with no line as `other`), and `done` is those published, or for kinds other than posts approved, scheduled or published. A line counts in months between its `from` and `until`. `describe` takes an id or a part of the name and adds the approvers' names and emails and the month's items.
  - `makeSpace {company, name?, retainer?, approvers?, volume?, skipSpace?}` (write) runs as the caller. It sends `client.make` unless the company is a client already (a proposal is taken). Then it makes each part the client does not link yet, and links it with `record.update` as soon as it is made:
    - a Tasks project `cw-<company>` with six onboarding tasks, made once its statuses exist;
    - a Docs page named after the client in the Volume named, with *Brand voice*, *Strategy* and *Reports* under it;
    - a private Nexus space `cw-<company>` (template `team`, `subject` the client).
    A part whose app is not installed, or refused, is listed in `skipped` with why. A part a failed earlier call made but did not link is found by its id and linked. It gives `{client, parts: {project, home, space, made, skipped}}`. It reads the parts it linked from graph variables, not the record, since the record's projection may not have folded the links yet.
  - `pipeline` (write) makes the CRM pipeline `client-work` (*Lead*, *Discovery call*, *Proposal sent*, *Won*, *Lost*) with `crm.pipeline.create`, once (Sales managers only).

Tests: Forge's `go test ./features/starter/crm -run TestClients` covers a won deal's proposal (once), *Make client space* and its retry, the month's counts, and a contributor who sees one client. Foundation's `go test ./features/clients/app` checks the document.

## Changed in forge 66c-1: reviewers

`cwClient.reviewers` (to-many relation to `user`) are the client's approvers invited to decide by a review link. The `inviteApprover` tool (`fn-clients-inviteApprover`, args `{client, contact}`, effect `write`) runs as the caller: it adds the contact's email as a guest of the tenant with *Add guest* (`identity.addGuest`, so only those holding `tenant.addGuest`, Owners and Administrators), grants the guest the approvals app's *Client approver* role on the tenant (*Grant role*), and adds the guest to `reviewers` and the contact to `approvers`; doing it again changes nothing and gives the same user. A contact without an email is refused. `approvals` is an optional requirement: without it the grant is refused.

## Changed in forge 66c-3: sending review links

`cwClient` has `reviewConnection` (a `mail.transport@1` connection: the sender's own outgoing mailbox) and `reviewFrom` (the address to send from). The `sendReview` tool (`fn-clients-sendReview`, args `{client, contact, note?}`, effect `external`) runs as the caller: it refuses without a connection, an address, the contact's email or a public address (*Review link address*), invites the contact with `fn-clients-inviteApprover` when needed, revokes the caller's earlier links for that guest and client (`fn-approvals-revoke`), makes a link (`fn-approvals-link`) and mails it through the connection (*Call connector* `mail.transport@1` `send`). A failed send says *the link was made but not sent* with the reason. Gives `{user, link, url}`.

Tests: Forge's `go test ./features/starter/crm -run TestClientReviewLinks` (the refusals, a link made though the mail failed, the address at the public address, earlier links revoked, another member's revoke leaving the sender's).
