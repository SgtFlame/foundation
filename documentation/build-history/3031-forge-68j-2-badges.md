### Part 68j-2: badges

Built for forge 68j-2 (`documentation/Nexus.md` › *Changed in forge 68j-2*): `nexusBadge` and `nexusBadgeHolder`, `nexus.badge.save|delete|give|take`, badges on invites, the live query `nexus.badges` (`features/nexus/badges`, wired in `wiring/nexusbadges.go`) and `people.name`'s `badges`.

Later parts must: give and take badges only through `nexus.badge.give|take` (or an invite), read who holds what only through `nexus.badges`, and never decide access by a badge.
