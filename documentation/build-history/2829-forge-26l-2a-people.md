### Forge 26l-2a: the People app

Built 2026-12-05 ([People.md](People.md), [RBAC.md](RBAC.md) › *Changed in forge 26l-2a*): the `people` library app (profiles, status, away periods, their commands and tools) seeded in every tenant, and app roles every member holds (`members: true`). Later parts: read a person's zone and hours from `peopleProfile` first; an app whose records every member should read gives a role `members: true` rather than asking for grants.
