# Bulk email

Sending marketing email and newsletters through a bulk provider account the tenant owns, for the go-to-market app's sends (forge iteration 62c).

## Built in forge 62c-1a

**The contract** (`features/mailbulk`): `mail.bulk@1`, which every bulk email provider type implements, so a send goes the same way through every provider:

| Operation | What it does |
|---|---|
| `identity.status` | `{domain}` gives whether the provider lets it send (`verified`), its DKIM state (`verified`, `pending`, `failed`, `none`) and the DNS `records` the provider asks it to publish (`{type, name, value, purpose}`); a non-domain is `invalid` |
| `send` | one message to 1 to 50 `recipients`, each its own copy: `{{field}}` placeholders in `subject`, `text` and `html` filled from the recipient's `merge` fields (and `{{name}}`, `{{to}}`; HTML-escaped in `html`, `mailbulk.Merge`) with its own `headers` (`List-Unsubscribe`). **Keyed twice**: the batch `key` (the connector ledger: a retried call gives the first results) and each recipient's `key` (a key sent before is `duplicate` with the first message's id). Each recipient is `accepted` with a `messageId`, `duplicate` or `rejected` with a `reason` (a bad address, one on the provider's suppression list) while the others go. A `from` on an unverified domain is `invalid` |
| `check` | signs in (`connection.test`) |

Events, by watch or callback, each with `id`, `messageId`, `to`, `at`: `delivered`, `bounced` (`type` permanent or transient, `reason`), `complained`, `opened` (unreliable), `clicked` (`url`). Go types are `mailbulk.Send`, `Recipient`, `Result`, `Identity`, `Record`; `mailbulk.CheckSend` checks a send the same way for every type (`MaxBatch` 50).

**The Bulk mail test server** (`features/mailbulk/bulktest`): the builtin type `bulktest.mail` over pretend provider accounts in memory; connections naming the same `account` share its domains, messages and suppression list; `domains` (comma separated) are verified from the start. As at Amazon SES's mailbox simulator, mail to an address at `bounce.test` bounces permanently and at `complaint.test` is marked as spam on its own; everything else is delivered. A permanent bounce or a complaint puts the address on the account's suppression list, so a later send rejects it. Its control contract `bulktest.control@1` has `verify` (a domain, optionally with DKIM failed), `bounce`, `complain`, `open` and `click` on a message, `fail` the next calls of an operation, and the `state` (messages newest first as each recipient got them, with their events; domains; suppressed addresses; faults). Its sessions `Watch` the account's events from a cursor. The live call `bulktest.call {connection, control, operation, args}` and the live query `bulktest.state {connection}` drive it, for Forge's `forge bulktest`. Its state lives in the process that serves the type.

**The suite** (`features/mailbulk/contracttest`): `contracttest.Run(t, call, Options{Domain, Verify, Unverified, To, Bounce, Events, Key})` checks that `check` signs in, `identity.status` gives the domain verified with records and refuses a non-domain, a send is accepted per recipient with merge fields, the same batch key gives the same results, a recipient key sent before is a duplicate, a bad address is rejected alone, an unverified domain, too many recipients and a missing subject are `invalid`, and (with `Events`) a permanent bounce comes back. Every `mail.bulk@1` type passes it: the test server here, Amazon SES against its simulator in 62c-1b.

Wired from `features/wiring/mailbulk.go`. Tests: `go test ./features/mailbulk/...`.
