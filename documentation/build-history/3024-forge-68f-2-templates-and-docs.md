### Part 68f-2: templates, moderators' channels and documents in channels

Built in forge 68f-2 (`documentation/Nexus.md` and `Live.md` › *Changed in forge 68f-2*): the `support` and `training` templates and `audiences` on `nexus.space.create`; `nexusChannel.moderators` kept by `nexus-onSpaceMember`; `nexus.doc {orSpace}`; `nexus.access` with no space; collaboration rooms remembering their tenant and `OpenDoc {tenant}` through the exported `liveservice.MemberArgs`; `AppEditorObject.tenant` sent in `ui.open` and on document rooms; icons `admin_panel_settings`, `how_to_reg`, `lock`, `person_remove` and `pin` in the renderer's icon map.

Later parts must: reach another tenant from a member's request only through `liveservice.MemberArgs`; give a new room-backed document kind the room's tenant (the room keeps the one it was opened in).
