### Part 68d-2: a guest's home, account and digest

Built in forge 68d-2 (`documentation/MultiTenant.md` › *Changed in forge 68d-2*): `guest.home`, a tenantless live query (`live.Query.Tenantless`) merging each guest tenant's Nexus channels, unread counts and notifications run as the guest there (`wiring.Env.Subscriptions`, `identity.GuestTenants`); the guest account route (`User.Avatar`, `Zone`, `GuestDigest`); the mention digest (hourly, daily by default, weekly or off) swept by every process and claimed per guest per period in `identity_guest_digests` (`guest.SendDigests`, `notifications.UnreadSince`), with a signed link to change it (`guest.DigestToken`, `/digest/<token>`).

Later parts must: draw the guest client's tenant rail and bell from `guest.home` (68g), and show a guest's name and avatar from their `User`, never a per-tenant profile.
