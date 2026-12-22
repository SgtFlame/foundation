# Monitoring

How a deployment watches itself: every machine's logs, and later its metrics and alerts, kept in the deployment's own VictoriaLogs and VictoriaMetrics, everything sent over NATS (forge iteration 72, `forge/documentation/plans/072-Monitoring.md`). [Logging.md](Logging.md) has the records themselves and the Log Explorer; Forge's `documentation/Deployment.md` has the `monitor` container they run in.

## Built in forge 72a-1: logs from every machine, through one gate

- **The gate** (`features/controlplane/gate`, `axiomd gate`, unit `axiomd-gate.service` in the `axiomd` package, not enabled) is the only way to the two stores, which listen on their own loopback. It runs beside them and is a client of the deployment's NATS, so no machine opens a connection to another: containers reach NATS and Vault, never each other.
  - **Who a request is from is its subject**, which NATS lets only that caller publish on. All are in the control account, under `ctl.mon.`:

    | Subject | Who | What |
    |---|---|---|
    | `ctl.mon.put.<kind>.<id>.logs` and `.metrics` (`ctl.Target.MonitorPut`) | that machine's `axiomd` (`ctl.DaemonPermissions`) | a gzipped batch; the reply carries the store's status |
    | `ctl.mon.server` | `serve`, as a user minted from the keys | any allowed request, as the headers `Method`, `Uri`, `Content-Type` and the body |
    | `ctl.mon.out.<id>` | the gate | an answer in numbered pieces of at most 256 KB, the last marked `End` |
    | `ctl.mon.in.<id>` | `serve` | `alive` every 15 s while it reads, `stop` when it leaves |

    The gate's own user may do nothing else (`gate.Permissions`; `cli nats user --account CTL --gate`, Forge's `forge monitor-creds`).
  - **Daemons only write**, as themselves: `Own` replaces a log record's `machine` and `source` (`machine`) and drops its tenant and user, and a metric gets `machine` as an extra label.
  - **The server reads, and writes its own records.** It may ask for `POST /insert/jsonline`, `POST /api/v1/import/prometheus`, VictoriaLogs' `/select/logsql/<one word>` and VictoriaMetrics' query, series, label, metadata and `status/tsdb` reads. Everything else is 404, deleting included.
  - `gate.Transport` is an `http.RoundTripper` over those subjects (`logging.Target.Via`), so `logging` and `logsservice` speak to the deployment's store as to one of their own, live tail included. A lost piece is an error, never a gap; both ends give up after three missed signs of life.
  - **Bounds**: one NATS message a request (8 MB), 8 MB unpacked, 5 MB a second a machine (429).
- **Shipping** (`features/controlplane/ship`): `axiomd host` and `axiomd agent` follow their machine's journal when `axiomd.json` says `shipLogs` (an enrollment file may, and a host hands its own on to the instances it makes). The cursor in `<state>/journal.cursor` moves only once the store has taken a batch (500 records or a second), so while NATS or the gate is away records wait in the journal and arrive afterwards with their own times, and a killed daemon repeats at most one batch. A batch the store finds malformed (400, 413) is dropped, and said.
  - A record is in our own field names: `app` the unit, `level` from the priority (PostgreSQL's and Go panics' from their text), `instance`, `source=machine`, `machine` the record it is known by.
  - `serve` sends its own records itself, so from its unit only what is **not** such a record is shipped: a panic, a crash, a library's print.
  - `Redact` cuts every query string and what follows `/r/`, `/f/`, `/join/`, `/prefs/`, `/t/`, `/book/`, `/hooks/cx/` and `/p/<tenant>/<slug>/i/`, since a private link is a key. A new public address with a token in it goes in that list.
  - A daemon enrolled before this part has no permission to send and is enrolled again (Forge's `axiomd` step does).
- **`serve --monitor`** (`$FOUNDATION_MONITOR=1`; needs `--nats-keys`) stores and reads logs there, in place of `--vlogs-url`. Until NATS is connected the queue is kept. The queue holds 10,000 records: what `serve` logs beyond that while NATS is down stays only in its own journal.
- **The database logger** (`features/db/Logger.go`): GORM's own logger printed slow queries with their values. Queries slower than 200 ms and failed ones are now `warn` records (`db` domain) with the SQL without values, the rows and the duration; a PostgreSQL data error, whose message quotes the value, is reduced to its code.
- **The Log Explorer** has `machine` beside the other stream fields, and `source` offers `machine`. These records have no tenant, so only who holds `logs.readAll` sees them.
- **Development**: `backend/scripts/victorialogs.sh` (v1.56.0) and `backend/scripts/victoriametrics.sh` (v1.159.0). Neither needs a gate: `--vlogs-url` reaches the first directly.
- **Tests**: `go test ./features/controlplane/gate ./features/controlplane/ship ./features/db`. With `VICTORIA_BIN` naming a folder that holds `victoria-logs-prod` and `victoria-metrics-prod`, `TestRealDatabases` runs the gate in front of the real ones. `FOUNDATION_TEST_POSTGRES` runs the logger's test on PostgreSQL.
