### Part 68k-1: direct messages in spaces

Built for forge 68k-1 (`documentation/Nexus.md` › *Changed in forge 68k-1*): `nexus.dm.start` with `nexusDmAsk` and the `onDmAsk` trigger, `nexusSpace.dms` and `nexusCommunity.dms` (`nexus.space.setDMs`, `community.update {dms}`), `nexusUserBlock` with `nexus.user.block|unblock` honoured by `dm.start`, `dm.open`, `message.post` and `onMessage`, and reports of direct messages to the space's moderators (`nexusReport.space`, `nexusModAction.space`).

Later parts must: start direct conversations between people of a space only with `nexus.dm.start`, and check `nexusUserBlock` wherever a person can reach another (68l's pushes, 68q's invitations to events).
