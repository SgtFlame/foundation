# Bulk email

Sending marketing email and newsletters through a bulk provider account the tenant owns, for the go-to-market app's sends (forge iteration 62c).

## Built in forge 62c-1a

**The contract** (`features/mailbulk`): `mail.bulk@1`, which every bulk email provider type implements, so a send goes the same way through every provider:

| Operation | What it does |
|---|---|
| `identity.status` | `{domain}` gives whether the provider lets it send (`verified`), its DKIM state (`verified`, `pending`, `failed`, `none`) and the DNS `records` the provider asks it to publish (`{type, name, value, purpose}`); a non-domain is `invalid` |
| `send` | one message to 1 to 50 `recipients`, each its own copy: `{{field}}` placeholders in `subject`, `text` and `html` filled from the recipient's `merge` fields (and `{{name}}`, `{{to}}`; HTML-escaped in `html`, `mailbulk.Merge`) with its own `headers` (`List-Unsubscribe`). **Keyed twice**: the batch `key` (the connector ledger: a retried call gives the first results) and each recipient's `key` (a key sent before is `duplicate` with the first message's id). Each recipient is `accepted` with a `messageId`, `duplicate`, `deferred` (62c-1b) or `rejected` with a `reason` (a bad address, one on the provider's suppression list) while the others go. A `from` on an unverified domain is `invalid` |
| `check` | signs in (`connection.test`) |

Events, by watch or callback, each with `id`, `messageId`, `to`, `at`: `delivered`, `bounced` (`type` permanent or transient, `reason`), `complained`, `opened` (unreliable), `clicked` (`url`). Go types are `mailbulk.Send`, `Recipient`, `Result`, `Identity`, `Record`; `mailbulk.CheckSend` checks a send the same way for every type (`MaxBatch` 50).

**The Bulk mail test server** (`features/mailbulk/bulktest`): the builtin type `bulktest.mail` over pretend provider accounts in memory; connections naming the same `account` share its domains, messages and suppression list; `domains` (comma separated) are verified from the start. As at Amazon SES's mailbox simulator, mail to an address at `bounce.test` bounces permanently and at `complaint.test` is marked as spam on its own; everything else is delivered. A permanent bounce or a complaint puts the address on the account's suppression list, so a later send rejects it. Its control contract `bulktest.control@1` has `verify` (a domain, optionally with DKIM failed), `bounce`, `complain`, `open` and `click` on a message, `fail` the next calls of an operation, and the `state` (messages newest first as each recipient got them, with their events; domains; suppressed addresses; faults). Its sessions `Watch` the account's events from a cursor. The live call `bulktest.call {connection, control, operation, args}` and the live query `bulktest.state {connection}` drive it, for Forge's `forge bulktest`. Its state lives in the process that serves the type.

**The suite** (`features/mailbulk/contracttest`): `contracttest.Run(t, call, Options{Domain, Verify, Unverified, To, Bounce, Events, Key})` checks that `check` signs in, `identity.status` gives the domain verified with records and refuses a non-domain, a send is accepted per recipient with merge fields, the same batch key gives the same results, a recipient key sent before is a duplicate, a bad address is rejected alone, an unverified domain, too many recipients and a missing subject are `invalid`, and (with `Events`) a permanent bounce comes back. Every `mail.bulk@1` type passes it: the test server here, Amazon SES against its simulator in 62c-1b.

Wired from `features/wiring/mailbulk.go`. Tests: `go test ./features/mailbulk/...`.

## Built in forge 62c-1b

**Amazon SES** (`features/mailbulk/ses`): the builtin type `mail.ses` implements `mail.bulk@1` on the SES v2 API with the tenant's own AWS account (no shared sending pool). Settings: `region`, `accessKeyId`, `secretAccessKey` (a secret), `configurationSet` (named on every send; its event destination is an SNS topic subscribed to the connection's hook address) and `topicArn` (when set, messages from any other topic are refused). Every request is signed with Signature Version 4 (`ses.Sign`, written from AWS's specification and checked against its test-suite vector; `ses.Verify` is the server side, used by the simulator).

| Operation | How |
|---|---|
| `check` | `GET /v2/email/account` |
| `identity.status` | `GET /v2/email/identities/<domain>`; the DKIM tokens become the three CNAMEs `<token>._domainkey.<domain>` → `<token>.dkim.amazonses.com`; a domain SES does not know is unverified with no records (add it in SES first) |
| `send` | the from domain checked first (cached ten minutes once verified; unverified is `invalid`), then one `POST /v2/email/outbound-emails` per recipient with its merged subject and bodies, its headers (`List-Unsubscribe`, `List-Unsubscribe-Post`), the configuration set and the tags `axiomKey` and `axiomTag<n>` |

SES has no idempotency key, so the connector ledger keys the batch, the session keeps the batch results and recipient keys it sent (a repeat in the same process gives the same results, a recipient sent before is `duplicate`), and only a crash between SES accepting a message and the ledger keeping the result can send one twice. **A throttle part way through a batch defers the rest**: the new status `deferred` (added to `mail.bulk@1`'s results) means "not sent, try again under a new batch key"; a throttle or outage on the first recipient is the call's own `rateLimited`/`unavailable` error, so a job retries it. A 401/403 is `auth`, not retried.

**Events through SNS** (callback scheme `sns`, added to `connectors.Receivers`): `Receive` checks the SNS message signature (SignatureVersion 1 SHA1 or 2 SHA256, RSA, over the type's fields in SNS's order, `SNSMessage.StringToSign`) with the certificate at `SigningCertURL`, fetched only over HTTPS from an `sns.<region>.amazonaws.com` host and cached; a `SubscriptionConfirmation` is confirmed by visiting its `SubscribeURL` (same host rule), so subscribing the topic to the hook needs no step in the AWS console beyond creating it. A notification's SES event (`eventType`, or `notificationType` from feedback forwarding) becomes one event per recipient: Delivery → `delivered`, Bounce → `bounced` (Permanent is `permanent`, Transient and Undetermined `transient`, the diagnostic code as `reason`), Complaint → `complained`, Open → `opened`, Click → `clicked` with the link; others are ignored. Event ids are `<connection>-<SNS message id>-<n>`, so SNS delivering a message again raises nothing new.

**The simulator** (`ses/sessim`, tests only): an HTTPS server written from AWS's API reference that checks each request's SigV4, keeps identities (`Verify`, `Add` for DKIM pending) and messages, answers errors as SES does (`X-Amzn-Errortype`), refuses sends past `Throttle(allow, n)`, acts on the mailbox simulator's `success@`, `bounce@` and `complaint@simulator.amazonses.com` (with `+labels`), and raises each message's SES events as SNS notifications signed by a certificate it serves (`Notifications`, `Subscribe`, `Open`, `Click`, `Forge` for a forged signature, `Confirmed`). `mail.ses` passes `mailbulk/contracttest` against it, with the bounce read back through `Receive`.

**Domain checks** (`features/mailbulk/dnscheck`): `dnscheck.Run(ctx, resolver, domain, records)` checks the records `identity.status` gave (CNAME or TXT), one SPF record (none is a warning, since the provider's return path passes SPF and DKIM carries DMARC; two, or `+all`, block) and a DMARC record at `_dmarc.<domain>` (missing blocks, since Gmail and Yahoo refuse bulk mail without one; `p=none` is a warning), each `ok`, `missing`, `wrong`, `warn` or `unknown` with the fix in plain words, and the report `ready` when no blocker fails. DNS goes through the `Resolver` seam (`net.DefaultResolver` is one); the Forge sending-domain page (62c-1d) shows it.

Wired from `features/wiring/mailbulk.go`. Tests: `go test ./features/mailbulk/...` (`ses`: the suite, the send's shape, throttles, identities, SNS receipt, bounces and complaints, metadata; `dnscheck`).

## Built in forge 62c-1c

**The shared send allowance** (`features/mailbulk/pace`): `pace.Take(ctx, kv, connection, n, Limits{Daily, PerSecond}, now)` reserves up to `n` sends from a connection's daily cap (per UTC day) and pace in the tenant's KV bucket `mailbulk_pace_<tenant>`, by compare-and-set, so processes sharing a connection never exceed it (`TestSharedCap`: four connections taking at once get exactly the cap). It gives `Granted` and the `Wait` before sending; past `MaxWait` (4 minutes), or with the day's cap spent, it reserves nothing and gives `ResumeAt`. The node *Send allowance* (`mail.bulkPace`; stubbed in sandboxed runs) wraps it, and the Go to market app's send job uses it ([GTM.md](GTM.md) › *Built in forge 62c-1c*).

## Built in forge 62c-1d

**Check sending domain** (`mail.domainCheck`, `dnscheck.Contribute(reg, resolver)`): `dnscheck.Run` as a node for actions, handlers, functions and agents, given the domain and identity.status's `records`; gives the `report` and `ready`. It reads the system's resolver unless given another; `dnscheck.Static` is a resolver over fixed records for tests and fixtures (every fixture that seeds the gtm app contributes the node). Forge's Go to market app shows it on its Sending tab with the provider's answer and a test send.
