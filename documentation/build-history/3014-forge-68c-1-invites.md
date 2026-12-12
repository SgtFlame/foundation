### Part 68c-1: invites

Built in forge 68c-1 (`documentation/Nexus.md` › *Changed in forge 68c-1*): Nexus space invites, personal (mailed through the tenant's `inviteConnection` or the deployment's sender, a member added at once) and open (a link and an eight-letter code unique in the deployment, `nexus_invite_codes`), `nexus.invite.create|revoke`, *Block this email* (`nexusBlock`, `nexus.block.create|remove`), the *Invite code* and *Mail an invite* nodes (`features/nexus/invites`, wired in `wiring/nexusinvites.go`), and `identity.MemberByEmail`, `TenantName`, `UserName`.

Later parts must: find an open invite only through `invites.Lookup` (codes are in the services account, not the tenant's); refuse a join whose address has a `nexusBlock` in the tenant; make the guest's membership as the app with `invite` set, so `onSpaceMember` vouches for it; and count an invite's `uses` with an expected-sequence update.
