## Forge 26b-2, more: correlated callbacks (2026-11-29)

*On connector event*'s `correlate {entity, field}` starts a trigger only on a callback whose correlation key a record holds, given as `record` (`connections.Deps.Correlate` = `recordsdata.FindBy` in `serve.go`; forge's `serve.go` too). Later parts: listen for an operation's callback with `correlate`, not by filtering in the graph.
