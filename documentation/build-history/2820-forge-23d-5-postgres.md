### Forge 23d-5: PostgreSQL

Built 2026-12-04 ([AIChatEmbed.md](AIChatEmbed.md), the `db.Open` line). `db.Open` opens a `postgres://` URL with its password given apart and refuses a database whose collation is not `C`. `serve --db` and `--app-db` take such URLs, the password coming from Vault's `server/postgres-password`. Usage's time buckets use `to_char` on PostgreSQL. `FOUNDATION_TEST_POSTGRES` runs every test database as a schema on a PostgreSQL server.

The packages that open databases pass on PostgreSQL 16. Three failures are not PostgreSQL's: `tasks` `TestTaskModel` fails on SQLite too (forge cleanup 0580), `game` timed out, and a few tests flake only while 25 packages run at once on 4 CPUs.

What later parts must do: create PostgreSQL databases with `LC_COLLATE 'C'`, and give raw SQL a PostgreSQL run.
