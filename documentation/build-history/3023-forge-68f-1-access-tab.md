### Part 68f-1: the Access tab's server side

Built in forge 68f-1 (`documentation/Nexus.md` › *Changed in forge 68f-1*): the `nexus.access` query over the node *Space access facts* (`nexus.accessFacts`) and `authz.TenantRoleChoices`; `nexus.space.askToWrite`, `nexusSpaceMember.askedAt` and the `onAskToWrite` trigger, cleared by `nexus.space.setRole`; `asked` on the `nexus.channels` query's spaces; `nexus.block.create {user}` through *Guest's email* (`nexus.guestEmail`); `identity.SpaceGuestCount`, `MemberCount` and `GuestEmail`.

Later parts must: read a space's access facts only through `nexus.access` (the guest client's role badge, 68g), and register `invites.ContributeAccess` in any registry that seeds the Nexus app (Forge's starter and golden fixtures do).
