### Forge 099-022: a person passes their own role to their agent (2026-12-21)

`Policy.MayGrantAgent`: a person grants an agent they made an app role they hold themselves, on the same resource, without `grant.write`; *Grant role* and *Revoke role* use it, so a Marketer's published sequence runs with the roles she holds ([RBAC.md](../RBAC.md) › *Changed in forge 099-022*). Later parts: grant an agent through *Grant role* (or `MayGrantAgent`), never by calling `MayGrant` directly, so a creator may pass their roles on.
