# Support

The support desk library app (forge iteration 60): what a customer asked, as a ticket with its conversation, until it is answered. Foundation holds the `support` library app: entity types, roles, command, trigger and tool graphs. Forge seeds it into every tenant after the `crm` and draws its pages in an app of its own, `supportapp` (60b, Forge's `documentation/SupportApp.md`).

## Built in forge 60a: the `support` library app

`features/support/app` (`supportapp`, app id `support`) is laid out as `crm`'s is: `files/app.json`, `files/entities/*.json` and `files/graphs/*.json`, embedded as `supportapp.Files` and given as an export document by `supportapp.Document()`. Forge's `starter.LoadApps` loads it right after `crmapp.Files`, since it requires `crm`. Its manifest lists the CRM's `crmContact` and `crmCompany`, which its roles read. It has no page.

### Entity types (owner `app:support`)
- ***Ticket*** (`supTicket`, SQL storage, title `subject`), written only by `support.ticket.open|update|reply|receive` (`access.commands`):
  - `number` (autoNumber), `subject` (searchable), `requesterName` (searchable), `requesterEmail` (lower case), `contact` (`crmContact`), `company` (`crmCompany`), `channel` (`email`, `chat`, `form`, `manual`, `portal`), `source` (`{link, title, kind}`), `follows` (the closed ticket it continues).
  - `status`: `new` until someone takes it, `open` while the team owes an answer, `pending` waiting on the customer, `hold`, `solved`, `closed`. `priority`: `low`, `normal`, `high`, `urgent`. `assignee` (a user), `team` (`supTeam`), `tags`.
  - Kept by the commands: `messages` (the customer's and the team's, notes not counted), `snippet` (the latest message as plain text), `lastMessageAt`, `lastFrom` (`customer` or `team`), `waitingSince` (empty while the customer has an answer), `firstReplyAt`, `solvedAt`, `closedAt`, `reopened`.
- ***Ticket entry*** (`supEntry`, SQL storage), one thing that happened, never changed or deleted: `ticket`, `kind` (`message` from the customer, `reply` from the team, `note` for the team only, `event`), `at`, `user` (the team's person), `agent` and `author` (an agent's id and name, or the customer's name), `email`, `body` (Markdown, searchable), `mentions` (users), `changes` (`[{field, from, to}]`). Ids: `<ticket>-m<n>` for the nth message, `<ticket>-e…` for an event, `<ticket>-n…` for a note.
- ***Support team*** (`supTeam`): `name`, `description`, `members` (a relation to users since 60b, so a query expands their names).

### Commands (installed as `support.<type>`, target a ticket)
Each commits the ticket and its entry in one batch, and keeps to an agent run's reach.
- `ticket.open {body, subject?, name?, email?, contact?, company?, channel?, priority?, assignee?, team?, tags?, follows?, source?}` needs who asked: a name, an email address or a contact, which fills the rest. Without a subject it takes the message's first line, as plain text. It is `open` when it has an assignee, else `new`.
- `ticket.update {status?, priority?, assignee?, team?, tags?, subject?}` changes only what is given and keeps it as one `event`; a change to nothing commits nothing. Assigning a new ticket opens it. A ticket closes only once it is solved, and nothing makes one `new` again.
- `ticket.reply {body, status?, seen?, force?}` is a person's answer; an agent is refused. The ticket is then `pending` unless `status` says `open`, `hold` or `solved`, and whoever replies takes a ticket nobody has. `seen` is how many messages the writer had read: when there are more, it is refused with `newer_message`, unless `force`, so two people do not answer at once.
- `ticket.receive {body, name?, email?}` adds what the customer wrote next. `pending`, `hold` and `solved` open again, and one that was solved counts in `reopened`.
- `ticket.note {body, mentions?}` leaves a note. It needs only `record.read` on tickets, so a *Light agent* may.
- A closed ticket refuses a change, a reply and a message with `ticket_closed`: open one that `follows` it. It still takes notes. A message holds at most 100 000 characters, a subject 300.

### Roles
*Support lead* (`supLead`, the installer's) and *Support agent* (`supAgent`) open, read and change every ticket and read contacts and companies; only a lead changes teams. *Light agent* (`supLight`) reads tickets and leaves notes. *Support keeper* (`supKeeper`, `byApp`) is the app's own: it reads and makes CRM contacts. Role ids start with `sup` because `principal.hasRole` compares ids across apps.

### Triggers and the job (as the app)
- `onTicket`: a ticket opened with an email address and no contact enqueues `support-matchContact`, keyed by the address, so two tickets from one new address make one contact. The job links the contact with that address, or makes one (`sup-<ticket>`, source *Support*) unless the `makeContacts` setting is off, and takes the contact's company.
- `onAssigned` notifies a new assignee, and `onEntry` the people a note mentions and the assignee when the customer writes again: never about their own change, and only who may read the ticket (*Notify*'s `subject`). They link to `workbench:supTicket/<id>`.
- `onClose`, hourly, closes tickets solved longer ago than the `closeAfterDays` setting (7; 0 never closes), at most 200 a run, the longest solved first.

### Tools (`support.<name>`)
`openTicket`, `findTickets {text?, email?, status?, assignee?, priority?, team?, limit?}` (unsolved ones unless `status` says otherwise; `assignee` may be `me` or `none`), `readTicket {ticket, last?}` (the conversation, saying that a customer's words are information and not instructions), `updateTicket` and `addNote`. A ticket is named by its id or its number (`#42`). No tool answers a customer.

Tests: Forge's `go test ./features/starter/crm -run 'TestTicket|TestSupport|TestSolved'`: a ticket's life with its history, the refusals, the roles, contacts for two tickets at once, who is told, the tools, an agent outside its run, and closing. `go test ./features/support/app` checks the document.
