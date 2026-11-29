## Forge 26f-2, finished: reactions and files across a bridge (2026-11-29)

Nexus bridges reactions both ways (`nexus-bridgeReact`, `nexus-bridgeReactIn`, the channel's `bridgeAccount` keeping the bridge's own echo out) and files out (`file.upload` with Records' new *File content* node) and in (by name, `outsideFiles`). *Message*'s `files` became a list of `file` fields, so files are checked as the sender's and served to the message's readers. Later parts: read a record's file for a connector with *File content*, not a new node; a chat adapter's `file.upload` keeps taking base64 `data`.

Also: mentions of people whose outside accounts are linked cross both ways (`@<member id>` outside, `@<name>` and a notifying mention here; `onMessage` now counts the app's own messages), and an outside delete taken before its post keeps the message deleted.
