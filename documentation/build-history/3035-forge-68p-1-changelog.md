### Part 68p-1: changelog channels

Built for forge 68p-1 (`documentation/Nexus.md` › *Changed in forge 68p-1*): `nexusChannel.changelogConnection|changelogRule|changelogPublish`, `nexusMessage.release`, the app-only `nexusChange`, `nexus.channel.setChangelog` and `nexus.changelog.publish`, the triggers `onChangelogPush` and `onChangelogMerged`, the jobs `nexus-changelogRelease` and `nexus-changelogMerged`, `nexus-changelogDraft` and the editable writer `nexus-changelogWrite`; the Git test server's `tag` control operation and tags in `listRefs` (`GitConnector.md`).

Later parts must: post a message a posts or chat list shows with `parent: ""` (the lists ask for top-level messages by it), and give the app's own entity types to its `admin` role, which its principal holds, or its jobs' writes are refused.
