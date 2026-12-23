### Forge 72f-2: what the load test found

Built 2026-12-22 (`documentation/Live.md` › *Changed in forge 72f-2*). `Projections.Get` keeps large values with what they were decoded to (`live.Decode`, shared, never changed); query graphs keep their watches between runs and run again only for what they read; expressions of bindings are compiled once; a PostgreSQL pool has at most 32 connections. `live/liveclient` follows queries, opens pages and writes in documents, for Forge's `forge load`.

A process follows each projection with one NATS consumer, shared by everyone who watches it (`live/project/shared.go`), and a `Get`, or a watch opened, within two seconds of this process's own commit on its keys waits for it to be folded (`committed.go`), so a command and then a read shows the change.

A page's session draws other people's changes together when it is busy (`ui.Session.draw`), and record queries that take long run again less often. They run again only for a record that concerns their answer (`data.Result.Concerns`): a new node that reads records in a query graph sets `livenodes.Read.Concerns` when it can tell, else every change of the type runs the graph again. After a conflict a command waits only for the targets that changed (`bus.waitChanged`).

***On record changed* gives `values` and `by`**: what the change itself set and who made it. Its `record` is read when the run starts and may hold a later change's values, so a trigger that acts on what a change says (who was assigned) reads `values`, never `record`: `support-onAssigned` told a new assignee twice when a ticket was reassigned at once.

Tests that read another process's change once, or a value a follower makes, must wait for the answer (`until`), as a subscriber would.

**In a graph, *Get record* and *Query* read again each time something pulls them**, so a value meant as *before the change* must be kept with *Set variable* before the command is sent: `tasks.setPlanning` gave the new values as `previous` once reads after a command were always fresh. Tenants that have the Tasks app installed keep the old graph until it is upgraded there.

A goroutine a query starts must end with the query's context, also when the channel it reads goes quiet: it holds the query's feed, and through it a whole page. `records.search` left one behind for each search (`search.Index.Changes` now closes its channel), so a server kept every page ever opened. Look for this by comparing heap and goroutine counts after people have come and gone twice, not once.

**A command's last try reads each target once** (`bus.execute`; `bus.Transact` on every try). A command that reads a record twice and finds it changed decides again, but its third try had no other, and committed: when the second read already showed the value it was about to write, its own change looked like none and was left out. In Billing's ledger a month's count missed entries that way when many posted at once. Now the decision agrees with what it read first, and the commit is refused (409 `conflict`) when something it changes moved on.

**SQLite transactions begin immediately** (`db.Open`, `_txlock=immediate`, forge 099-034): one that read and then wrote was refused at once when another had written in between, and a follower refused that way runs again only seconds later. So never use a transaction for reads alone, nor do slow work in one.
