### Forge 60a: the support library app (2026-12-22)

`features/support/app` holds tickets, their entries and teams ([Support.md](../Support.md)). A records filter now takes a computed field (`records/data/Find.go`): a ticket is found by its autoNumber, where before *is computed and cannot be set* refused every value.
