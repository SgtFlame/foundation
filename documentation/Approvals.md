# Approvals

The approvals library app (forge iteration 66, `forge/documentation/plans/066b-Approvals.md`): someone asks people to approve a content item, a social post or a Docs page as it is now, and a publish goes ahead only while the approval still holds. Foundation holds the `approvals` library app: entity types, roles, command, trigger and tool graphs. Forge seeds it into every tenant right after `clients` and draws its cards and lists (66b-2).

## Built in forge 66b-1: the `approvals` library app

`features/approvals/app` (`approvalsapp`, app id `approvals`) is laid out as `clients`' is: `files/app.json`, `files/entities/*.json` and `files/graphs/*.json`, embedded as `approvalsapp.Files` and given as an export document by `approvalsapp.Document()`. Forge's `starter.LoadApps` loads it after `clientsapp.Files`. It names `gtm` and `docs` as optional apps and lists their `gtmContentItem`, `gtmSocialPost` and `docsPage` in its manifest's `entities`, because its *Approvals manager* role reads them, so the app's change triggers can start on them.

- **Entity types** (owner `app:approvals`):
  - *Approval request* (`apprRequest`): `entity` and `record` (the subject), `version` (the subject's `_seq` when asked), `shown` (the text the approvers see and the gate compares: an item's title and body, a post's `network: text`, a page's content `hash`), `title`, `requestedBy`, `approvers` (user ids, a relation to `user` since 66b-3), `rule` (`any`, the default, or `all`), `due`, `status` (`waiting`, `approved`, `changes`, `withdrawn`, `stale`), `group` (requests asked together), `approvedBy`, `decidedAt`, `note`. Only the app changes a request; a person creates one only waiting, unapproved and as themselves.
  - *Approval decision* (`apprDecision`, id `<request>-<user>-<version>`): `request`, `by`, `verdict` (`approve` or `changes`), `comment`, `version`, `audience` (the asker and approvers, who read it), and `outcome` (`counted` or `refused`, with `reason`), set by the app.
- **Roles**: *Approvals member* (`members: true`, every member holds it) asks for approval, decides, and reads only the requests they asked or are asked to decide and the decisions whose `audience` names them (row rules). *Approvals manager* (the installer's) holds every action on both types and reads the subjects. The app's principal holds both.
- **Commands** (installed as `approvals.<type>`):
  - `request.ask {entity, id, approvers, rule?, due?, group?, title?}` reads the subject and makes a waiting request at the target with its version and `shown`; refused for a missing subject, another entity type, or no approvers.
  - `request.decide {verdict, version, comment?}` at a request makes the sender's decision; refused when the sender is not an approver, the request is not waiting, or with `version_changed` when `version` is not the request's.
- **Triggers** (as the app):
  - `onDecision` folds a new decision into its request with the request's `_seq` expected (a conflict fails the job retryably): `changes` sets `changes`; `approve` under `any` sets `approved`, and under `all` adds the approver to `approvedBy` and approves once every approver has. It marks the decision `counted`, or `refused` with why (a request no longer waiting), and notifies the asker (`approvals:<request>:<status>`).
  - `onContentItem`, `onSocialPost` and `onPage` (on `updated`) call `fn-approvals-recheck`, which marks the subject's waiting and approved requests `stale` when its `shown` text changed, so an edit after asking holds the publish until approval is asked again.
- **Tools** (`approvals.<name>`):
  - `ask {subjects: [{entity, id}], approvers, rule?, due?}` (write) sends `request.ask` per subject with one `group`, and gives `{group, requests, refused: [{entity, id, reason}]}`.
  - `gate {entity, id}` gives `{approved, status, request, reason}`: approved only when the subject's latest request is approved and its text is still the text approved (else `stale`). A publish checks it at the moment it publishes (62h-2).
  - `status {entity, id}` adds the latest request and its decisions, newest first.
  - `waiting` gives `{toDecide, asked}`: the waiting requests the caller has yet to approve, and those the caller asked.

Tests: Forge's `go test ./features/starter/crm -run TestApprovals` covers asking a group with a refused subject, who reads a request, two approvers under `all`, a stranger's and a wrong version's verdicts refused, the gate before and after approval, an edit making it stale, and `changes` ending a request. Foundation's `go test ./features/approvals/app` checks the document.

## Changed in forge 66b-3

`requestedBy`, `approvers` and `approvedBy` of `apprRequest` and `by` of `apprDecision` are relations to `user` (to-many for the lists), still holding user ids as text, so a page names the people by expanding them (`expand: ["approvers"]`, `_expanded.<field>._title`); rules and graphs read them as before.

## Changed in forge 66c-1: the Client approver role

The manifest's third role, *Client approver* (`clientApprover`, `guests: true`), is what a client's reviewer holds as a guest of the tenant: it reads only the `apprRequest`s naming them in `approvers` and the decisions on those (the member role's decision rule), and creates decisions, so `request.decide` takes their verdict; it reads no subject (content item, post or page), since the request holds what was asked about (`shown`). It is granted on the tenant, by the clients app's `inviteApprover` tool (`documentation/Clients.md` › *Changed in forge 66c-1*); a guest never holds `member`, which is `members: true` only.

## Changed in forge 66c-2: review links

A client reviewer decides on a public page, `/r/<token>`, without an account session (`features/approvals/public`, registered by `wiring/approvals.go` through `wiring.Feature.Routes`).

- **The link** is an *Approval link* record (`apprLink`): `title` (the client's name, the page's heading), `token` (`r<tenant>_` and 43 base64url characters, from *Random token*), `guest` (the reviewer, a guest of the tenant), `client`, `by` (the member who sent it), `connection` (the sender's outgoing `mail.transport@1` connection), `from`, `expiresAt` and `revoked`. Members create and update only their own links (row rule on `by`); the tenant's Owner deletes them. The tool `approvals.link {guest, title, client?, connection?, from?, days?}` (graph `fn-approvals-link`, default 30 days) makes one and gives `{link, token, path}`.
- **The code**: opening a link shows *Email me a code*; the code (six digits, ten minutes, single use) is mailed to the guest's email through the link's connection as its sender (`sendReviewCode`). Five wrong codes lock the link for an hour; a link sends at most three codes in ten minutes. Codes, rate counts and the signing key live in the tenant's JetStream (`approvals_codes_<t>`, `approvals_rates_<t>`, `approvals_keys_<t>`), so any process verifies a code another sent.
- **The session** is a signed, HTTP-only cookie (`axiom_review`, path `/r/<token>`, 30 days), so a forwarded link still asks its holder for a code, and one link's session never opens another.
- **The page** lists, as the guest (`authz.MarkGuest`, the *Client approver* role's row rules), the waiting and recently decided requests naming them, with what was asked about (`shown`, never the subject). *Approve* and *Ask for changes* (a comment required) send `approvals.request.decide` as the guest with the version shown, so a request changed since the page was drawn is refused (`version_changed`, 409, "changed since you opened"); *Approve all* decides every waiting one. A revoked, expired or unknown link, or one whose `guest` is not a guest, answers 404 *This link does not work*. The page works without JavaScript, follows the reader's colour scheme, and is sent with `no-store` and a strict CSP.

Tests: `go test ./features/approvals/public` (the code flow across two processes, a wrong code from a forwarded link, single use, comments for changes, the guest's decision, a stale version, sessions per link, revoking, rate limits, expiry and locks).

## Changed in forge 66c-3: links mailed and revoked

- *Review link address* (`approvals.reviewUrl`, `features/approvals/nodes`, pure) gives a link's full address, `<public address>/r/<token>`, or a `problem` when the token is empty or no public address is known (the forms section's *Public address*, then the connector hooks' public base URL, then `serve --public-url`; `wiring/approvals.go` passes Forms' `formsBase`). Every Forge fixture that seeds the starter registers it (`approvalsnodes.Contribute(reg, nil)`).
- `approvals.link` also gives `url` from it, and leaves `connection` empty when none is given.
- `approvals.revoke {guest?, client?}` (graph `fn-approvals-revoke`) revokes the caller's links that still work for a guest, a client or both, leaving other people's, and gives their ids.
- The review page lists a waiting request the guest already decided at its version under *Decided* (*You approved it*, *You asked for changes*), read from their own `apprDecision`s, so a second decision right after a first never posts the first request again while `onDecision` folds it, and a request under `all` stops waiting for them once they decided. A refused decision is logged with its reason.

## Changed in forge 66d-4b: connect requests

A client may be asked to sign their own social account in from their review link, so the freelancer never holds the client's password. `apprConnect` is one such request: `title`, `guest` (the reviewer asked), `by`, `connection` (a tenant connection), `client`, `network`, `status` (`asked`, `connected`, `withdrawn`), `account` and `connectedAt`. `approvals.askConnect {guest, connection, title, client?, network?}` (`fn-approvals-askConnect`, as the caller) withdraws the caller's earlier asked requests for the connection and makes the request; a member makes and changes only their own, a manager all, the Client approver reads those naming them, and only the app marks one connected.

The review page lists the guest's asked requests under *Connect your accounts*, each with a *Connect* link (`GET /r/<token>/connect/<request>`, a navigation since the page's CSP allows forms only to itself): after checking the session and that the request names this guest, it starts a hand-off sign-in (`oauth.StartHandoff`, Connectors.md › *Changed in forge 66d-4a*) with a fresh nonce in the cookie and returns to `/r/<token>?oauth=done`. When the page next sees a request's connection signed in, it marks the request `connected` as the approvals app (command id `review-connected-<request>`, so once) and shows it as connected. Tested by `public` `TestConnectAccount`.

Since 66d-4b Forge's starter seeds `approvals` before `clients`, whose manifest reads `apprConnect`.

## Changed in forge 66e-3: shared documents

A finished document (a client's monthly report) can be shared with a client's reviewers to read, not to approve. `apprShare` holds a copy of it as sent: `title`, `guests` (the reviewers who may read it), `by`, `client`, `entity` and `record` (what it was made from; one share per record), `doc` (the document file `{format: 1, doc}`, its live tables holding the values they showed), `note`, `sharedAt` and `revoked`. `approvals.share {title, guests, doc, client?, entity?, record?, note?}` (`fn-approvals-share`, as the caller) makes it, or replaces the caller's earlier share of the same record (copy, guests and note, shown again if revoked). A member makes and changes only their own, a manager all, and the Client approver reads those naming them until revoked.

The review page lists them under *Shared with you*, newest first (a link made for a client shows only that client's), each with *Read* (`GET /r/<token>/s/<share>`: the document as a page through `prosemirror.HTML`, with print styles so the browser's print makes the PDF, and a CSP allowing only inline styles and `data:` images) and *Download Word file* (`GET /r/<token>/s/<share>/docx`, `docx.Write`). Both need the link's session and a share naming the guest, not revoked, of the link's client. Tested by `public` `TestSharedDocument`.

## Changed in forge 66f: a post passes by its item

A client approves a content item (the Clients app asks for its drafts as items), while a publish asks the gate about the social post. So `fn-approvals-gate` judges a `gtmSocialPost` that nobody asked about on its own by its content item: approved when the item's latest request is approved and the item's title and body are still what was approved; stale once the item changes after asking. A post with requests of its own is judged by those alone, as before.

## Changed in forge 66g-2: approval cards in the space

- **A request posts itself.** `approvals.request.ask` enqueues the job `approvals-postCard` once per group (job id `apcard-<group>`, three seconds later so the group's other requests are there, run as the asker through the command's outbox). The job finds where the group belongs: a content item's or post's `company`, or for a Docs page the client whose `home` is the page or one of its ancestors; a client whose space is open (`cwClient.spaceOpen`, 66g-1) gets the card in `<space>-approvals`, a client whose space is not open gets none, and a subject of no client goes to the channel named by the `gtm` app's setting **`approvalsChannel`** (empty: nowhere). It posts with `nexus.message.post` at the target `appr-<group>`, so a retry posts nothing more: a subject line (*Approval asked: <title> and N more*), the group's titles, the due date, the approvers as mentions (so their notifications point at the card) and the record card `{entity: "apprRequest", id: <request>, view: "approvals.card"}`. A subject asked again (`askAgain`) whose earlier group has a card is posted as a reply in that card's thread (*Asked again: …*). The job returns `{status: posted|none|refused, channel, message|why}`; a refusal (the asker may not start posts in the channel) is not retried.
- **`approvals.card {request}`** (a query guests may hold) is what a card draws: the request's group as the reader may read it, each subject's **latest** request (so a card moves back to *Waiting* when a subject is asked again), its `shown` text, status, rule, approvers, `approvedBy`, `note`, `mine` (the reader is asked to decide it) and its counted decisions `{by, verdict, comment, at}`, with the group's `title`, `requestedBy`, `due` and overall `status` (`approved` when every item is, else `changes`, `waiting`, `stale`, `withdrawn`). `shared: false` when the reader may read none of it: the card shows *Not shared with you* (a guest approver not named on the request, under 66c-1's row rule).
- Deciding from the card is `approvals.request.decide` as the reader, under the same role and row rules as the review page; the card's buttons and the comment posted in its thread are the clients' (66g-4).
