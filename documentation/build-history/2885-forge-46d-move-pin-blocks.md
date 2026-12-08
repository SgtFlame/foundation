## Forge 46d: moving and pinning planned blocks
Built 2026-12-08 (`documentation/Calendar.md` › *Changed in forge 46d*). A person moves or pins a planned block only with `calendar.block.set`, and any change they make to a block plans their time again (`onBlockChanged`). Views and the chat (46e) send it rather than `record.update` on the block.
