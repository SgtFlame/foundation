### Part 68a-1: space roles

Built in forge 68a-1 (`documentation/Nexus.md` › *Changed in forge 68a-1*): a Nexus space's roles are viewer, writer, moderator and owner; viewers read, react and reply in threads but start nothing; `nexus.space.setRole` changes roles (moderators only between viewer and writer, the owner makes moderators, nobody becomes owner); `nexusSpaceMember` is written only by the space commands (`access.commands`); a channel's `postRole: moderator` keeps posting to its leads. Old `member` rows read as writer. Later parts compare space roles with `member` mapped to `writer`.
