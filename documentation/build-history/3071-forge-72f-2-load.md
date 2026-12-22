### Forge 72f-2: what the load test found

Built 2026-12-22 (`documentation/Live.md` › *Changed in forge 72f-2*). `Projections.Get` keeps large values with what they were decoded to (`live.Decode`, shared, never changed); query graphs keep their watches between runs and run again only for what they read; expressions of bindings are compiled once; a PostgreSQL pool has at most 32 connections. `live/liveclient` follows queries, opens pages and writes in documents, for Forge's `forge load`.

A process follows each projection with one NATS consumer, shared by everyone who watches it (`live/project/shared.go`), and a `Get`, or a watch opened, within two seconds of this process's own commit on its keys waits for it to be folded (`committed.go`), so a command and then a read shows the change.

Tests that read another process's change once, or a value a follower makes, must wait for the answer (`until`), as a subscriber would.

**In a graph, *Get record* and *Query* read again each time something pulls them**, so a value meant as *before the change* must be kept with *Set variable* before the command is sent: `tasks.setPlanning` gave the new values as `previous` once reads after a command were always fresh. Tenants that have the Tasks app installed keep the old graph until it is upgraded there.
