# People

The People library app (`features/people`, forge 26l-2a; plan forge `026l-2-ProfilesStatus.md`): who the tenant's people are and whether they are around. It is seeded in every tenant by `wiring.Feature.Seed` (`people.SeedApp`, as Tasks is).

## Built in forge 26l-2a

- **`peopleProfile`**, one per person, its id their user id: `user`, `zone` (IANA), `workingHours` (`{mon: [{start: "09:00", end: "17:00"}], …}` in their zone; a day left out is off, none at all means the `calendar` section's default), `pronouns`, `title`, `phone`, `avatar` (a file) and `status` (`{kind: available|dnd|busy|custom, emoji, text, until, setAt}`; a status whose `until` has passed reads as cleared, so nothing clears it on time). A profile is made by its person's **first write**: identity has no joining event an app can follow, and a missing profile reads as the defaults.
- **`peopleAway`**, a person's away periods, any number, planned ahead: `user`, `start`, `end` (instants in UTC; whole days with `allDay`, from the first day's midnight to the midnight after the last in their zone), `message` (Markdown), `source` (`manual`, or `hr` for approved time off, which only the app writes), `cover` (a user id).
- **Access**: the *Member* role has `members: true` and `guests: true` (RBAC.md › *Changed in forge 26l-2a*), so every member and guest reads every profile and away period with no grant. The types' access rules keep each record to its person: a user creates and updates only a record whose `user` is theirs, and only `manual` away periods; the app and service principals may write any.
- **Commands** (graphs `cmd-people-*`): `people.profile.update {set}` (zone, workingHours, pronouns, title, phone, avatar; null clears), `people.status.set {kind, emoji?, text?, until?}`, `people.status.clear`, `people.zone.set {zone, replace?}` (the browser's first-sign-in call, refused when a different zone is set unless `replace`), each targeting the caller's own user id; `people.away.add {start, end, allDay?, message?, cover?}` (target the new id), `people.away.update` and `people.away.remove` (only their person, only `manual` ones).
- **Tools** (manifest `tools`, writes that ask in a chat): `people.setStatus {kind, emoji?, text?, until?}` (kind `clear` clears) and `people.addAway {start, end, allDay?, message?, cover?}`.

Working hours may end at `24:00` (the midnight after), so `00:00` to `24:00` is the whole day.

## Built in forge 26l-2b

- **`people.availability {users}`** (graph `qry-people-availability`, up to 50 user ids) answers, as the viewer may know it, `{people: [{user, state, label, until, localTime, zone, zoneSet, offsetMinutes, away, status, meeting, calendarKnown}]}`. The `state` is the first of:
  1. `away`: an away period holds now (`away` gives its message and cover, `until` its end);
  2. `dnd`: a do-not-disturb status not yet ended;
  3. `off`: outside their working hours in their zone (`until` is when the next working span starts, within a week);
  4. `busy`: an occurrence now on a calendar they own that the viewer may read (`calCalendar.owner`, not cancelled, not transparent); `meeting.title` only when the viewer may read the event, so a free/busy share shows *In a meeting*;
  5. `available`: `until` is the next meeting or the end of their working span.
  A custom status's emoji and text follow the label (`Available · 🍜 Lunch`). `label` is in the person's zone (`back Mon 9:00 AM (their time)`); `localTime` is their time now, `zone` their profile's, else the `calendar` section's default as the viewer resolves it (`zoneSet` false). `calendarKnown` says whether any calendar of theirs is visible to the viewer: without the Calendar app, or with no share, nothing is known, and they read as free, as `calendar.findFreeTime` treats them.
- The query **runs again when the clock changes its answer** with Live's *Rerun at* (Live.md › *Changed in forge 26l-2b*): at the earliest of a status ending, an away period starting or ending, a working span starting or ending, and a meeting starting or ending. Zones are checked and converted by Calendar's *Zone info* node (an unknown zone reads as UTC), and the Calendar types are read with *Query*'s `quiet`, so a tenant without Calendar, or a viewer who may not read it, gets no failure.
- Calendar is in `requires.optionalApps`; the document carries the three calendar types it reads as `appParts`, which an import no longer requires of a tenant when their app is optional (Apps.md › *Changed in forge 26l-2b*).
- **Tool** `people.availability {users}` (`fn-people-availability`, read): the same answer, for "is Mei around?" or "when is Ken back?".

## Built in forge 26l-2c

- **`people.hours {users, from?, to?}`** (graph `qry-people-hours`): for those of the users (up to 100) with a profile or away periods, `{people: [{user, zone, workingHours, away: [{start, end}]}]}`, the away periods overlapping the window (now for 60 days by default). Calendar's `calendar.findFreeTime` reads it quietly first (Calendar.md › *Changed in forge 26l-2c*).
- **Hours fall back** in one order everywhere: the profile's zone and hours, else the person's Calendar availability (`calAvailability`, read quietly), else the `calendar` section's defaults. Nothing is copied from `calAvailability` into profiles (the plan's copy would go stale while a tool still writes `calAvailability`); a person moves to their profile by setting hours there.
- **Agents read people**: the member roles are held by the tenant's agents too (RBAC.md › *Changed in forge 26l-2c*), so a channel agent's prompt says who of the members is around (Nexus.md › *Changed in forge 26l-2c*) and the Scheduler's free time skips someone away.

Not built yet: the profile card, the status menu and presence (`online`) (26l-3).

## Tests

`go test ./features/people`: `TestProfiles` (everyone, a guest too, reads profiles and away periods without a grant; each person changes only their own, around the commands too; status set, refused and cleared; the zone set once; away periods planned, changed and removed; both tools), `TestAvailability` (each rule in order with relative times in Tokyo and Chicago, a person without a profile, a meeting seen by the Owner with its title, not seen by someone without a share, seen as *In a meeting* through a free/busy share, and the tool), `TestAvailabilityFollowsTheClock` (do not disturb ends on its own in an open subscription), `TestHours` (profiles and away periods in a window) and `TestDocument`; Forge's `features/starter/calendar` `TestFreeTimeReadsProfiles` (a profile's zone wins over Calendar availability, an away day is busy).
