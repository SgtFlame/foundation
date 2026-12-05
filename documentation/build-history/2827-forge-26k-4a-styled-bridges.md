### Forge 26k-4a: posts and forums across bridges

Built 2026-12-05 ([Connectors.md](Connectors.md) › *Changed in forge 26k-4a*, [Nexus.md](Nexus.md) › *Changed in forge 26k-4a*): `chat.messaging@1` carries channel styles, subjects and tags; Teams channels are posts channels and Discord forums are forum channels; the Nexus bridges keep subjects, tags and a forum topic's board. Later parts: a new chat type with styled channels passes `contracttest.RunStyles`; a service that gives our own posts back without their key needs the bridge's wait (by subject) or a key of its own.
