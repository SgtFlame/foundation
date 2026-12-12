### Part 68a-2: audiences

Built in forge 68a-2 (`documentation/Nexus.md` › *Changed in forge 68a-2*): a Nexus space's audiences give everyone holding a tenant role, or every member, a role in it, checked at each request; `nexus.space.setAudiences`, the hourly `onAudienceSweep`, the *Tenant roles* node (`authz.tenantRoles`, `authz.TenantRoles`, `HoldsRole`, `IsMember`) and `principal.holdsRole`/`principal.member` in row rules.

Later parts must: read a person's space role through the audience-aware expression the space commands use (own role or audience role, the higher), never `nexusSpaceMember.role` alone; never let an audience reach a guest (`member` and `holdsRole` are false for guests); and give an app role that sends space commands `entity:nexusSpace.read` (with a `false` row rule if it should see none), since those commands now read the space.
