## Forge 26d-1, more: superseded app projector generations dropped (2026-11-29)

`project.Projections` gains `DropProjector`, `NoteResolved` and `DropResolved`; the `apps.projectors` follower drops an app's generations its install no longer runs. Later parts: a resolver that makes per-version projectors notes them under a family and drops by it.
