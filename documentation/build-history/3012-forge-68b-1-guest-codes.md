### Part 68b-1: guest codes and the guest session

Built in forge 68b-1 (`documentation/MultiTenant.md` › *Changed in forge 68b-1 and 68b-2*): `features/identity/guest` (the `/api/v1/guest/` routes: status, code, verify, refresh, logout), the `identity.mail` and `identity.guest` app-scope sections, guest hosts (`identity.OnGuestHost`, `wrong_host` both ways), and guest sessions with no tenant (`Signer.VerifyGuest`, `Sessions.StartGuest`/`RotateGuest`, `axiom_guest_*` cookies). `wiring.Env.Identity` gives a feature the application database, the signer and the services JetStream.

Later parts must: accept a guest session only where the guest feature says (the live connection in 68d through `guest.Authenticate`), never behind `rest.RequireUser()`; send deployment mail (codes, invites, digests) only through `identity.mail`, never a tenant's connection, unless the tenant set its own invite sender.
