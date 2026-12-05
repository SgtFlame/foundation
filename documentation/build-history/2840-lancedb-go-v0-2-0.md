### lancedb-go v0.2.0: no more Rust in the build

Changed 2026-12-05 ([AIChatEmbed.md](AIChatEmbed.md) › *lancedb-go version*): go.mod pins lancedb-go v0.2.0, the first official release with full-text search, in place of a `main` commit compiled from Rust. It is pure Go and brings LanceDB's native library as a Go module, so `build.sh` builds with `CGO_ENABLED=0` in seconds and the release needs no Rust, protoc or cache. Keyword searches use `ITableQueryV2.SelectV2`; the serve units (`agent.ServeTemplate`, `host.sh`, `seed.sh`) set `LANCEDB_C_CACHE_DIR` under a `CacheDirectory`.

What later parts must do: run LanceDB-using code on glibc 2.35+ (Ubuntu 22.04 or later). Give any new unit that runs `serve` a `CacheDirectory` and `LANCEDB_C_CACHE_DIR`, since the library is extracted there on first use. Write predicates with single-quoted strings (`quote`). Use the V2 interfaces for anything the legacy `ITable` refuses.
