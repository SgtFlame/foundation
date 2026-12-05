# People

The People library app (`features/people`, forge 26l-2a; plan forge `026l-2-ProfilesStatus.md`): who the tenant's people are and whether they are around. It is seeded in every tenant by `wiring.Feature.Seed` (`people.SeedApp`, as Tasks is).

## Built in forge 26l-2a

- **`peopleProfile`**, one per person, its id their user id: `user`, `zone` (IANA), `workingHours` (`{mon: [{start: "09:00", end: "17:00"}], …}` in their zone; a day left out is off, none at all means the `calendar` section's default), `pronouns`, `title`, `phone`, `avatar` (a file) and `status` (`{kind: available|dnd|busy|custom, emoji, text, until, setAt}`; a status whose `until` has passed reads as cleared, so nothing clears it on time). A profile is made by its person's **first write**: identity has no joining event an app can follow, and a missing profile reads as the defaults.
- **`peopleAway`**, a person's away periods, any number, planned ahead: `user`, `start`, `end` (instants in UTC; whole days with `allDay`, from the first day's midnight to the midnight after the last in their zone), `message` (Markdown), `source` (`manual`, or `hr` for approved time off, which only the app writes), `cover` (a user id).
- **Access**: the *Member* role has `members: true` and `guests: true` (RBAC.md › *Changed in forge 26l-2a*), so every member and guest reads every profile and away period with no grant. The types' access rules keep each record to its person: a user creates and updates only a record whose `user` is theirs, and only `manual` away periods; the app and service principals may write any.
- **Commands** (graphs `cmd-people-*`): `people.profile.update {set}` (zone, workingHours, pronouns, title, phone, avatar; null clears), `people.status.set {kind, emoji?, text?, until?}`, `people.status.clear`, `people.zone.set {zone, replace?}` (the browser's first-sign-in call, refused when a different zone is set unless `replace`), each targeting the caller's own user id; `people.away.add {start, end, allDay?, message?, cover?}` (target the new id), `people.away.update` and `people.away.remove` (only their person, only `manual` ones).
- **Tools** (manifest `tools`, writes that ask in a chat): `people.setStatus {kind, emoji?, text?, until?}` (kind `clear` clears) and `people.addAway {start, end, allDay?, message?, cover?}`.

Not built yet: availability (26l-2b: the `people.availability` query and tool, *Rerun at*), the calendar reading profiles and agents seeing a person's state (26l-2c), the profile card and status menu (26l-3).

## Tests

`go test ./features/people`: `TestProfiles` (everyone, a guest too, reads profiles and away periods without a grant; each person changes only their own, around the commands too; status set, refused and cleared; the zone set once; away periods planned, changed and removed; both tools) and `TestDocument`.
