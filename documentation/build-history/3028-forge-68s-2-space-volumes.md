### Part 68s-2: read-only Volumes in spaces

Built for forge 68s-2 (`documentation/Nexus.md` and `RBAC.md` › *Changed in forge 68s-2*): `authz.Vouch` and `authz.WithoutVouchers`; *Readable Volumes* (`kb.readableVolumes`, `kbnodes.ContributeVolumes`); `nexusSpace.volumes`/`volumeTitles` and `nexus.space.setVolumes`; `features/nexus/library` (the `volume.read` voucher for those holding a role in a space, the guest queries `nexus.space.library` and `nexus.space.file`), wired from `wiring/nexuslibrary.go`; channel agents searching their space's Volumes.

Later parts must: register *Readable Volumes* in every fixture that seeds the Nexus app (`kbnodes.ContributeVolumes`); read a space's Volumes only through the library queries or a vouched check, never by walking the knowledge base for a guest.
