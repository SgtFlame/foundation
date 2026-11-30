## Forge 26a/26b leftovers: a deleted connection is cleaned up at its service (2026-11-29)

The connections follower unregisters a deleted connection's hook and revokes its OAuth tokens (`connections.TokenRevoker`, `oauth.Tokens.Revoke`) before purging its secrets, with `cx.resolve` answering from the connection's last state meanwhile. Later parts: a new kind of state a connection leaves at a service is removed in `cleanUp`.
