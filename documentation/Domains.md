# Domains

Internet domains whose DNS Axiom keeps (forge 23k-2): a contract for DNS providers, the records of the Infrastructure tenant, and the checks that keep them right. The pages are Forge's Infrastructure app.

## Contents
- [DNS providers](#dns-providers)
- [A domain](#a-domain)
- [Checks](#checks)
- [Who may change one](#who-may-change-one)
- [A feature that needs records](#a-feature-that-needs-records)
- [Trying it and tests](#trying-it-and-tests)

## DNS providers
`dns.zone@1` (`features/dns`) is the one contract: `zone.list`, `zone.get`, `zone.ensure`, `records.list`, `records.apply {zone, set, remove}` and `check`. Nothing deletes a zone.

`records.apply` takes what the zone should have, so doing it again changes nothing. A type gives a `dns.Backend` and `dns.Session` plans the changes the same way for all of them:
- A record set that is not Axiom's and has other values is **kept**, and the outcome says what is there. `take` replaces it.
- SPF is one record per domain: a needed `include` is added to the one there.
- A TXT set is shared: the texts of others stay.

| Type | What |
|---|---|
| `dns.azure` (`dns/azure`) | Azure DNS through Azure Resource Manager (`features/azure/arm`, shared with `infra.azure`), signed in as a service principal. New zones go in one resource group; zones elsewhere are named in `zones`. A set is written whole under its etag, and whose it is is in the metadata `axiom` |
| `dnstest.zones` (`dns/dnstest`) | The DNS test server, in memory. `dnstest.control@1` acts as the world around it: `put` (a record made by hand), `delegate` (the registrar) and `fail`; the live call `dnstest.call` drives it. The server resolves names under `.test` through it |

A new type passes `dns/contracttest`.

## A domain
`infraDomain` is an entity type of the `infrastructure` library app, in the root tenant; its id is the name with `_` for each dot. Nobody may write one with `record.*`: only `features/domains` does, as the service. It holds what is needed (`wants`, each with who needs it), what the last check found of each (`records`: *right*, *blocked* by one made by hand, or *missing*), the zone's other records, the name servers to set and those the world sees.

Its state is `new` until the first check, `waiting` while the registrar names other servers, `live`, or `problem` with the reason in `note`.

## Checks
A check (`domains.Check`, the job graph `domains-check`) makes the zone when there is none, applies the records, looks the name servers up in public DNS, writes what it found and asks for the next: every 5 minutes for two days while it waits, then hourly; daily once live; hourly while something is wrong. Jobs are keyed by the domain and named by their time, so several processes check once. `domains.Start` looks hourly for a check that was lost.

What the provider refuses becomes the domain's state, not a failed run. A connection that was refused is tested again before each use, since a new account can take minutes to be known.

## Who may change one
`domain.manage` on `app` (class `admin`): a super administrator, in the root tenant. The tools and live calls `domain.show`, `add`, `setRecord`, `removeRecord`, `takeOver`, `check` and `remove` and the *Change domain* node (`domains.change`, for a page's button) run the same code. An answer about a record made by hand carries the values the person was shown (`seen`) and is refused when others are there now. `remove` leaves the zone and its records.

## A feature that needs records
`domains.SetNeeds(args, deps, name, who, needs)` replaces all that `who` (such as `mail`) needs of a domain; what is no longer needed is removed at the next check. A person cannot remove those, and a domain with any cannot be removed. Never call `dns.zone@1` from a feature. Mail is the first ([MailService.md](MailService.md)).

## Trying it and tests
`go test ./features/dns/... ./features/domains`. By hand, a `dnstest.zones` connection in the root tenant with Forge's `forge domain` and `forge dnstest`.
