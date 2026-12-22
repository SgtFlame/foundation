# Notifications

One place where every app sends what a person must see, such as a mention, a review waiting, new mail or an agent's question (forge `plans/archive/026e-1-Notifications.md`). This part is the data and the `notify` path. The surface (the workbench bell, its panel, toasts and browser notifications) is 26e-2.

## Built in forge 26e-1

**The entity type.** A notification is a record of the tenant's `notification` entity type (`notifications/notification.json`, owner `tenant`). Its fields are `recipient` (a user id as text), `app`, `kind`, `title`, `body`, `link` (a `workbench:` link), `key`, `read` and `created`. It has the index `by_recipient` over `recipient` and `created`.

Its own access rules allow read, update and delete only to the recipient (`string(record.recipient) == principal.user`), and allow create to no person. A type's own rule is the only one that restricts tenant Administrators, so not even they read someone else's notifications. Service principals skip the rules, and only the tenant's service principal makes notifications.

`notifications.Ensure` imports and publishes the type in a tenant the first time it is needed. It uses fixed command ids, so when several processes ensure at once, the streams drop the copies.

**Notify.** `notifications.Notify(args, deps, Notification{Recipients, App, Kind, Title, Body, Link, Key})` works like this:
- It checks that the sender holds `notification.create`. The new resource type `notification` has one action, `create`, of class `create`, marked `Apps` so an app's principal holds it in its tenant with no grant.
- It makes one record per distinct recipient, as the tenant's service principal.
- The record id is `n` followed by the first 24 hex digits of the SHA-256 of the recipient and the key (`RecordID`). A key such as `<app>:<subject>:<kind>` therefore notifies each recipient once, so a retried job or a second process makes nothing new. Without a key, each call makes new records.
- `App` defaults to the sender app's id.

The node *Notify* (`notify.send`) is allowed in `server.action`, `app.trigger`, `ui.handler` and `function` graphs. It takes `recipients` (a user id or a list), `title`, `body`, `link` and `key`, and gives the record `ids`. A sandboxed run (`bus.DryOf`) notifies no one. It is not offered in command graphs: there, notify from a trigger on the record a command writes.

**Reading.**
- `notifications.mine {unread?, limit?, cursor?}` is `records.find` over the caller's own notifications, newest first, 50 per page.
- `notifications.count {}` is `records.aggregate`, counting the caller's unread notifications as `{groups: [{key: null, values: {count}}]}`, with no groups when there are none.

Both delegate to the records queries with their params fixed to the caller, so they stay current the same way, and a principal that is not a user is refused. Marking one read is `record.update {entity: notification, set: {read: true}}`, and dismissing is `record.delete`, both as the recipient. The live call `notifications.readAll` (`MarkAllRead`) marks every unread one read and ends with `done {count}`.

**Wiring.** `serve.go` calls `notifications.ContributeAccess` and `notifications.Contribute(registry, func() notifications.Deps { return recordDeps })`. `notifications.Deps` is `records/data.Deps`.

**Tests.** `go test ./features/notifications` checks:
- two recipients are notified once each, and a retry with the same key makes nothing;
- each person reads only their own notifications, and counts follow reads;
- nobody else can mark a notification read or make one by hand;
- *Mark all read* touches only the caller's;
- an anonymous principal cannot notify.

**Not built yet.** The sources that turn Requirements mentions and Mail's review queue into notifications (Forge graphs, with 26e-2). Retention (purging read notifications after the `notifications` section's `keepDays`). The check that an app notifies only people who may read the subject. (All three built since: see *Changed in forge 26e* below.)

## Built in forge 26e-2

The notification centre, in `frontend/common/src/notifications/`:
- **The bell** (`NotificationBell.tsx`) sits at the foot of the workbench's main menu, above the Workspaces menu. Its badge is `notifications.count`, and it opens a panel of the caller's latest 30 notifications (`notifications.mine`), unread ones marked with a dot. Opening one follows its `workbench:` link through the subject openers (`openWorkbenchLink`) and marks it read (`record.update` on the notification, as its recipient). *Mark all read* calls `notifications.readAll`.
- **New notifications** arriving while the page is open show a toast with an *Open* button. While the tab is hidden, they show as a browser notification instead, once the person has allowed it from the panel's *Notify me while this tab is hidden*. Those waiting when the page opens are not toasted.
- The logic (`notificationText.ts`: what is new, how long ago, reading the count) is tested by `yarn test`.

Not built yet: a per-person setting for which kinds notify, the Requirements and Mail sources, and Forge's *Notification list* and *Inbox view* prefabs.

## Changed in forge 26e: settings, subjects and retention

- **The `notifications` section** (`notifications.ContributeSettings`, Settings › Applications › Notifications): `keepDays` (30) is how long a read notification is kept, and `muted` lists the kinds a person is not notified of, as a kind (`mention`) or an app's kind (`nexus:mention`). `serve.go` sets how it is read with `notifications.SetSettings` (`config.Read` as the principal); without it the defaults hold.
- **Muted kinds**: `Notify` reads each recipient's section as that person and skips them when the notification's kind is muted.
- **Subjects**: `Notification.Subject {entity, id}` (the *Notify* node's `subject` input) names the record a notification is about. A recipient who may not read it (`record.read` on its type, then its read rule, as that person, guests marked with `authz.MarkGuest`) is not notified. Give a subject whenever there is one, so an app never tells someone of what they may not see.
- **Retention**: when a recipient is notified, their read notifications older than `keepDays` are deleted, up to 50 at a time and at most once an hour per process (`notifications.Purge`, as the service principal; deleting twice changes nothing, so every process may purge). There is no timer: someone notified again is purged then.
- **`Ensure`** retries: a first use racing another (seen as *the draft changed since rev 1*) reads the draft again and publishes the rev it finds, one at a time per process.
- `TestMutedSubjectsAndRetention` covers them. Forge sources call *Notify* with subjects: Requirements' mentions of people (`requirements-onPersonMention`) and Mail's drafts waiting for review (`mail-onDraftToReview`).

## Changed in forge 26l-3c: quiet times

The bell holds new notifications (no toast, no browser notification) while its person is on Do not disturb or away, says *Notifications paused until …* with *Resume*, and gives what it held once when the quiet time ends ([People.md](People.md) › *Built in forge 26l-3c*). Notifications are still made, listed and counted as before; only how the browser tells the person waits.

## Changed in forge 49c-2: an action button

A notification may carry one button, `action {title, command, target, args}` (the *Notify* node's `action` input; a `json` field on the type, added to a tenant's published type by `Ensure` when it lacks it). The command must be one of the sending app's own (`<app>.…`, and the notification must name its `app`), or `Notify` refuses with 400 `bad_notification`; the bell shows the button under the time and sends the command **as the recipient**, then marks the notification read, so the command decides whether they may. Assignments' people's steps use it for *Done* (`Assignments.md` › *Built in forge 49c-2*). `TestActionButton` and `TestEnsureAddsNewFields` cover it.

## Built in forge 68l-1: web push

Notifications reach people's browsers and phones as Web Push (forge `plans/068l-1-WebPush.md`), in `features/notifications/push`, wired by `wiring/webpush.go`.

**Sending.** `push.Send` encrypts a payload for one subscription as one `aes128gcm` record (RFC 8291) and posts it with a VAPID authorization (RFC 8292: an ES256 JWT for the push service's origin, 12 hours, with the deployment's contact as `sub`), a `TTL` and an `Urgency` (`high` for mentions, replies and direct messages). A 404 or 410 is `ErrGone`; a 429 or 5xx is retryable. A push carries only `{title, body, link, tenant, tag, kind, app, scope}`, the title cut to 100 characters and the body to 120, never a message whole.

**The key.** The deployment's VAPID key is the `webpush` section's secret `vapidKey` (app scope; in Vault when the server has one). The first process to need it makes one and stores it as the root tenant's service, by the section's revision, so two processes settle on one. Never change it: every browser would have to subscribe again. The section also holds `contact` (the deployment mail sender's address, else the first guest host, when empty), `ttlHours` (12) and `allowHosts`.

**Where pushes go.** Only to a browser's own push service (`push.KnownServices`: Google's FCM, Mozilla's, Apple's and Windows'), over https on the default port, or to a host the section's `allowHosts` names, such as a stand-in in a walk (`push.Allowed`, checked at subscribing and again at sending). The server never posts to an address a person made up.

**Who gets what.** Everything a person sets is theirs in every tenant, in the services account's KV: their browsers in `push_subscriptions` (`<user>.<id>`, the id from the endpoint) and their settings in `push_prefs` (`<user>`, changed by compare-and-set). A person sets a **level** per scope in a tenant (`<tenant>/<scope>`, or `*` for their own default): *All* (`all`) lets every push through, *Mentions and replies* (`mentions`, the default) all but kind `message`, *Nothing* (`nothing`) none. **Quiet hours** (`{from, to, zone}`, the browser's zone, past midnight allowed) hold every push back; the notification is still in the bell and the digest. A notification read or dismissed before its push goes out is not pushed.

**Delivery.** `Notify` hands every notification it makes, or made before, to the pusher (`notifications.SetPusher`), with each recipient's record id and the notification's new `scope` (the *Notify* node's `scope` input); the *Push* node (`notify.push`, also a `kind` input) pushes without a notification, for what stays out of the bell. Wiring publishes them on the services account's `PUSH` work queue (`push.send.<tenant>`, deduplicated by key for ten minutes), and every process sends from its one shared consumer (`push.Serve`): a push goes to each of a recipient's browsers once, claimed in `push_sent` (`<user>.<browser>.<tag>`, kept 7 days, the tag being the notification record, else the key), a 410 drops the browser, and a busy service gives the claim back and the message is tried again with backoff, up to six times.

**Live.** `push.settings` (guests too, tenantless) is the caller's `{publicKey, browsers, levels, quiet}`, kept current. The calls (guests too, naming a tenant they are in): `push.subscribe {subscription, label?}` (the browser's `PushSubscription.toJSON()`), `push.unsubscribe {id | endpoint}`, `push.setLevel {scope, level | null}` (in the frame's tenant), `push.setQuiet {from, to, zone}` (`{}` turns them off) and `push.test` (a push to all their browsers, whatever their levels).

**Nexus.** Its mention, reply and forum notifications carry the space as their scope (`nexusSpace:<id>`; a direct conversation started in a space, its `dmSpace`; else `nexusChannel:<id>`). Every message is also pushed (`nexus-onMessage`) to the channel's other people, but those it mentions (they get the mention) and those who blocked its author: kind `dm` in a direct conversation, else `message`, titled with the author's name and the channel.

**The stand-in.** `push/pushtest` is a push service and fake browsers in one: `Subscribe` makes a subscription, a push is checked (VAPID signature and audience, TTL, encoding), decrypted and kept, `End` makes the next push get 410 and `Status` answers every push with a status. Its `Handler` also serves `POST /subscribe`, `GET /pushes` and `POST /end/<id>` for walks.

**Tests.** `go test ./features/notifications/push` (`TestWebPush`: signature, TTL, a short body, one push per notification, a read one not pushed, a 410 dropping the browser; `TestBusyServiceRetries`; `TestLevelsAndQuietHours`; `TestOnlyPushServices`; `TestPublishAndServe`) and nexus `TestPushes`.

**Not built yet.** Subscribing from the guest and Axiom clients, their service worker and the levels on the account page and per space (68l-2); native push in the native apps (87d).

## Changed in forge 68w-1: plain bodies

A notification's body is plain text: the bell, the toast, web push and the digest all show it as it is, and a push is drawn by the browser itself. So the graphs that notify about something written (`nexus-onMessage`, `nexus-onPostReply`, `nexus-onForumWatch`, `nexus-onReport`, `tasks-onComment`, `docs-onComment`) pass it through *Plain text* with `max: 140` (`Cognition.md` › *Changed in forge 68w-1*) on its way to *Notify* or *Push*.
