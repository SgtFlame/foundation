### Part 68r-1: space and channel documents

Built in forge 68r-1 (`documentation/Nexus.md` and `ServerUI.md` › *Changed in forge 68r-1*): `doc`, `docTitle`, `docText`, `docAt`, `docBy` on Nexus spaces and channels and a forum's `blurb`; the `nexusDoc` collaboration kind (`features/nexus/spacedocs`) whose saves are the app's `saveDoc` commands; `setDoc`, `docSeen`, `nexusDocSeen` and the `nexus.doc` query; starter documents; channel agents given the documents; `doc.pinnedHeader` and `doc.richText`'s `room` prop; `authz.IsOwner` true for a Global spaces administrator in the global tenant.

Later parts must: draw a channel's and space's document with `doc.pinnedHeader` over `nexus.doc`, marking it seen on `expand` (68f-2, the guest client 68g), and edit it through its `nexusDoc` room, never with `record.setRichText`.
