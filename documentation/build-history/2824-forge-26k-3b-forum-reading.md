### Forge 26k-3b: reading and watching a forum

Built 2026-12-05 ([Nexus.md](Nexus.md) › *Changed in forge 26k-3b*): `nexus.forum.markRead` keeps a person's `nexusTopicRead` per topic (last reply number read, only forward) and board (when seen); `nexus.forum.watch` keeps `nexusWatch` on a forum, board or topic, and `onForumWatch` tells watchers of new topics and replies with `onPostReply`'s keys; `nexusMessage.helpful` counts 👍. Later parts: 26k-3c's move and merge must carry a topic's read marks and watches (ids `<topic>-<user>`) and renumber replies, since read marks hold reply numbers.
