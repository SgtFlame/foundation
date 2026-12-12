### Part 68e-1: global spaces

Built in forge 68e-1 (`documentation/Nexus.md` › *Changed in forge 68e-1*): the global tenant (2) made a hosting tenant with no members and the Nexus app (`identity.EnsureGlobalTenant`, `wiring/globalspaces.go`); the *Global spaces administrator* role (120; new `authz.Role` fields `Pinned`, `Fences`, `SuperOnly`); member frames naming tenant 2 (`liveservice.Global`); `members` meaning every Axiom member there (`authz.SetMembersAnywhere`, `identity.MembersAnywhere`); `nexus.global.join` and `nexus.space.joinEveryone`; `guest.home`'s `offered`.

Later parts must: open global spaces in the Messaging app through frames naming tenant `2` (68f-2), label a global space's `members` audience *Every Axiom member*, and join members through `nexus.global.join`, never by an invite.
