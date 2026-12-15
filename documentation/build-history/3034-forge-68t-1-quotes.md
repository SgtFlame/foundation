### Part 68t-1: quoting a library file

Built for forge 68t-1 (`documentation/Nexus.md` › *Changed in forge 68t-1*): `nexusMessage.docQuote` checked by `nexus.message.post`, the guest-readable live query `nexus.quote` (`features/nexus/library/quote.go`, contributed by `library.Contribute`) with the composer's `warn`, `source` on `nexus.space.file`, and `mui.markdown`'s `highlight` and `select` (`MarkdownText`'s `highlight` and `onSelectText`, `components/markdown/passage.ts`).

Later parts must: give a new kind of quotable document its own source scheme and a branch in `nexus.quote`, so the quote block and the warning work unchanged. A Go query whose value a graph reads (a prefab's logic, *Run query*) returns JSON-shaped maps (`library.plain`), since expressions read a struct's Go field names.
