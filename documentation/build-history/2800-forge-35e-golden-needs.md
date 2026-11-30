### Forge 35e: what the Docs golden test needs

Built 2026-11-30 ([Docs.md](Docs.md) › *Built in forge 35e*): the docs app's `createDatabase` tool (a database with its properties and views in one call), `docs.read` giving the page as a citable passage that opens its tab, and *Call graph* with *Catch failures* keeping a callee's own `error` output. Later parts: graphs that call another with *Catch failures* and check its `error` now see the callee's refusals; reading a document in a tool should hand back a passage so the reply can cite it.
