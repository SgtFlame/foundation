### Part 68c-2: joining and leaving

Built in forge 68c-2 (`documentation/Nexus.md` › *Changed in forge 68c-2*): the join pages and API on the guest host (`features/nexus/public`), `nexus.invite.join` and `nexus.space.approve`, `onJoinRequest` and `onSpaceLeft` with *Leave tenant* (`nexus.leaveTenant`), space guests (`Membership.Via`, `AddGuestArgs.Space`/`Allowance`, `space_full`) and the space guests allowance, joins an hour with proof of work, guests' `standing: guest`, *Current user*'s `guest` output, `authz.Owners`, `identity.SpaceGuest`, and `guest.IssueCode`, `CheckCode`, `SignedIn`, `Level` for other guest pages.

Later parts must: join people only through `nexus.invite.join` as the app; count space guests only through `AddGuest` with `Space`; and grant guests only roles marked `guests: true`.
