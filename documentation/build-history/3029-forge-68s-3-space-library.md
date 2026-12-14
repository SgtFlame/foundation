### Part 68s-3: a space's Library

Built for forge 68s-3 (`documentation/Nexus.md` › *Changed in forge 68s-3*): `nexus.space.search` (retrieval as the tenant's Nexus service, narrowed to the space's Volumes), `attach` on `nexus.space.library` (`library.MayAttach`), `library` on `nexus.channels`' and `guest.home`'s spaces, `kb.volumes` listing by grants alone, and the Library page's icons in `iconMap.ts`.

Later parts must: search a space's Volumes for a guest only through `nexus.space.search`, never with a retrieval of the guest's own.
