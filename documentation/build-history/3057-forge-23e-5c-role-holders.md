### Forge 23e-5c: role holders (2026-12-20)

*Role holders* (`authz.roleHolders`): the people holding some roles on the tenant (built-in ids, `<app>:<role>` or the running app's own role), for a trigger that notifies them, such as forge's Infrastructure app telling the administrators that a run failed or a weekly check found upgrades ([RBAC.md](../RBAC.md) › *Changed in forge 23e-5c*). Later parts: to tell the holders of a role something, list them with this node at the moment of telling, never by copying people into records.
