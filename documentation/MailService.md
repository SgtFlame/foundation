# Mail service

Mail on Axiom's own servers, per domain and tenant (forge 23k-3): a super administrator says which tenant may send from a domain Axiom looks after ([Domains.md](Domains.md)), the tenant's mail administrators make mailboxes there, and people use them without typing a server, port or password. It sends; receiving is forge's 23h. The pages and the connection type `mail.axiom` are Forge's.

## Contents
- [Services that send](#services-that-send)
- [A domain's mail service](#a-domains-mail-service)
- [Preparing a domain](#preparing-a-domain)
- [Who may do what](#who-may-do-what)
- [Sending a message](#sending-a-message)
- [What is read](#what-is-read)
- [Trying it and tests](#trying-it-and-tests)

## Services that send
`mail.hosting@1` (`features/mailhosting`) is the one contract for a service that sends mail for domains: `domain.ensure`, `domain.get`, `domain.verify`, `domain.send`, `domain.stop`, `sender.ensure`, `sender.remove` and `check`. It prepares sending; the mail itself goes out over SMTP. Every operation can be repeated. A type gives a `mailhosting.Backend` and passes `mailhosting/contracttest`.

| Type | What |
|---|---|
| `mail.azure` (`mailhosting/azure`) | Azure Communication Services through Azure Resource Manager (`features/azure/arm`): the email service's domains, their checks, their link to the communication service, and each address that may send (Azure sends only as registered ones, at most 100 a domain) |
| `hosttest.mail` (`mailhosting/hosttest`) | The Mail hosting test server, in memory. `hosttest.control@1` and the live call `hosttest.call` have it accept or refuse a check, refuse an address, or fail |

## A domain's mail service
`infraMailService` is an entity type of the `infrastructure` library app, in the root tenant; its id is the domain's (`example_com`). Only `features/mailservice` writes one. It holds the tenant, whether it sends, the limits, the state, **the mailboxes** and the addresses registered at the sending service.

One record holds all of it on purpose: a domain has one tenant, an address one mailbox and a limit one count, and each is settled by the record's expected sequence, whichever process asks.

A mailbox has an id made with it and never used again. A connection names that id, so whoever is given a former address later does not get the former person's mailbox.

The section `mail.service` (app scope) holds what the sending service lets the whole deployment send (100 an hour, 30 a minute), how much of the hour is kept for the deployment's own mail (20), and what a service has when nothing else is said: 10 mailboxes, 1,024 MB each, 30 messages an hour.

## Preparing a domain
A check (`mailservice.Check`, the job graph `mail-service-check`) goes as far as it can: adds the domain to the sending service, has the domain hold the records that prove it (`domains.SetNeeds`, as `mail`), asks for each check, turns sending on, and registers the mailboxes' addresses. It writes the state (`new`, `preparing`, `ready`, `problem`, `off`) with the reason in `note`, and asks for the next: each minute while something moves, every 5 minutes while it waits for somebody, hourly after two days or while something is wrong, daily once ready. `mailservice.Start` looks hourly for one that was lost.

- **DMARC** is added (`p=none`) only where the domain has none.
- **An address the service refuses** is written down with why (`refused`) and tried again; the others send.
- **What fails** at the service becomes the state, not a failed run.

## Who may do what
- **`mailService.assign` on `app`** (class `admin`, a super administrator): `mailService.enable`, `change`, `check`, `remove`, `show`.
- **`connection.manage` on the tenant's `mail` connectors** (the *Mail administrator* role, tenant administrators): `mailbox.create`, `change`, `remove`, `list`, in their own tenant's domains only.

Each is a tool and a live call; the nodes *Change mail service* and *Change mailbox* do the same for a page's button, as the person who pressed it.

*Remove* is refused while there are mailboxes. It stops the sending and takes back the records mail needed, except for the domain the deployment's own mail is sent from. Turning sending off holds for the very next message and removes nothing.

## Sending a message
`mail.axiom` (Forge) asks two things for each message:
1. **`mailservice.Sender(tenant, mailbox, from)`**: that the service and the mailbox are on and the address is the mailbox's own. It reads the record each time.
2. **`mailservice.Take(service, people)`**: a share of the hour. Counts are kept per minute in the root tenant's JetStream and changed by compare-and-set, so several processes stay within one limit. Each **recipient** counts as one, as the sending service counts and bills them. Past the tenant's hour, or the deployment's less its reserve, the answer is `*Busy` with when to ask again. `CountOwn` counts the deployment's own mail and never makes it wait.

The deployment's own connection (`identity.mail`, reached through `wiring.Env.MailRelay`) then sends. A tenant never holds its password, which could send as every domain.

What is sent is counted as usage of the tenant's with no price (feature `mail`): `send` with its bytes, and `mailboxes` once a day with how many are on ([Usage.md](Usage.md)).

## What is read
- **`mail.service`** (a live query for any member): the caller's tenant's domains, their state, and their own mailboxes; every mailbox, shared ones too, for a mail administrator. A tenant cannot read the record itself.
- **`mail.tenants`**: tenants to choose from, for who may turn mail on.

## Trying it and tests
`go test ./features/mailhosting/... ./features/mailservice`. By hand: the root tenant with a `dnstest.zones` and a `hosttest.mail` connection, and Forge's `forge mailservice`, `forge mailbox` and `forge hosttest`.

Not yet run against real Azure.
