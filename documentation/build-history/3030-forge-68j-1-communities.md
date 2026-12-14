### Part 68j-1: communities

Built for forge 68j-1 (`documentation/Nexus.md` › *Changed in forge 68j-1*): `nexusCommunity` and `nexus.community.create|update|setSpaces|move`, `nexusSpace.community`, invites placing joiners in several of a community's spaces (`spaces` on `nexus.invite.create`, made by `nexus.invite.join`), and `communities` on `nexus.channels` and `guest.home`.

Later parts must: group spaces only through a community's `spaces` (set by `nexus.community.setSpaces`, which keeps each space's `community` in step), and move people between cohorts only through `nexus.community.move`; never give a community access of its own.
