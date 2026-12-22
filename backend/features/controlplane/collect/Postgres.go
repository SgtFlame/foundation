package collect

import (
	"context"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/jackc/pgx/v5"
)

var (
	pgConns     = metrics.Read("axiom_postgres_connections", "Connections to PostgreSQL (type: active, idle, idle_in_transaction, other).", "type")
	pgLimit     = metrics.Read("axiom_postgres_connections_limit", "Connections PostgreSQL allows at once.")
	pgWaiting   = metrics.Read("axiom_postgres_waiting", "Statements waiting for another's lock.")
	pgLongest   = metrics.Read("axiom_postgres_longest_transaction_seconds", "Age of the oldest transaction still open; a long one keeps dead rows from being cleaned up.")
	pgTx        = metrics.Read("axiom_postgres_transactions_total", "Transactions of each database, by how they ended (outcome: committed, rolled_back).", "database", "outcome")
	pgBlocks    = metrics.Read("axiom_postgres_blocks_total", "Blocks each database asked for (type: memory, found there; disk, read).", "database", "type")
	pgDeadlocks = metrics.Read("axiom_postgres_deadlocks_total", "Deadlocks PostgreSQL broke by failing a statement.", "database")
	pgTemp      = metrics.Read("axiom_postgres_temporary_bytes_total", "Written to temporary files by queries too large for memory.", "database")
	pgWAL       = metrics.Read("axiom_postgres_wal_bytes_total", "Written to the write-ahead log.")
	pgSize      = metrics.Read("axiom_postgres_size_bytes", "Size of each database on disk.", "database")
	pgTableSize = metrics.Read("axiom_postgres_table_size_bytes", "Size of each database's 20 largest tables, indexes included.", "database", "table")
	pgLive      = metrics.Read("axiom_postgres_rows", "Rows of each database, as last estimated (type: live; dead, waiting to be cleaned up).", "database", "type")
)

// postgres reads a PostgreSQL on this machine as the role axiomd, a member
// of pg_monitor, which sees the figures and no table's rows.
type postgres struct {
	m    *Machine
	conn *pgx.Conn // kept: a connection each time would itself be a load
}

func (p *postgres) here() bool {
	return p.m.Root != "" && p.m.Postgres != "" || p.m.here("/var/run/postgresql/.s.PGSQL.5432")
}

func (p *postgres) open(ctx context.Context, db string) (*pgx.Conn, error) {
	c, err := pgx.Connect(ctx, p.m.Postgres+" application_name=axiomd dbname="+db)
	if err != nil {
		return nil, err
	}
	_, err = c.Exec(ctx, "SET statement_timeout = '4s'")
	return c, err
}

func (p *postgres) activity(ctx context.Context, b *metrics.Batch) (err error) {
	if !p.here() {
		return nil
	}
	if p.conn == nil || p.conn.IsClosed() {
		if p.conn, err = p.open(ctx, "postgres"); err != nil {
			p.conn = nil
			return err
		}
	}
	defer func() {
		if err != nil && p.conn != nil {
			_ = p.conn.Close(context.WithoutCancel(ctx))
			p.conn = nil
		}
	}()
	var active, idle, inTx, other, limit, waiting, longest, wal float64
	err = p.conn.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE state = 'active'),
		count(*) FILTER (WHERE state = 'idle'),
		count(*) FILTER (WHERE state LIKE 'idle in transaction%'),
		count(*) FILTER (WHERE state IS NULL OR state NOT IN ('active', 'idle') AND state NOT LIKE 'idle in transaction%'),
		current_setting('max_connections')::float8,
		count(*) FILTER (WHERE wait_event_type = 'Lock'),
		coalesce(extract(epoch FROM max(clock_timestamp() - xact_start) FILTER (WHERE pid <> pg_backend_pid())), 0)::float8,
		(SELECT wal_bytes FROM pg_stat_wal)::float8
		FROM pg_stat_activity WHERE backend_type = 'client backend'`).
		Scan(&active, &idle, &inTx, &other, &limit, &waiting, &longest, &wal)
	if err != nil {
		return err
	}
	b.Put(pgConns, active, "active")
	b.Put(pgConns, idle, "idle")
	b.Put(pgConns, inTx, "idle_in_transaction")
	b.Put(pgConns, other, "other")
	b.Put(pgLimit, limit)
	b.Put(pgWaiting, waiting)
	b.Put(pgLongest, longest)
	b.Put(pgWAL, wal)

	rows, err := p.conn.Query(ctx, `SELECT s.datname, xact_commit::float8, xact_rollback::float8, blks_hit::float8, blks_read::float8,
		deadlocks::float8, temp_bytes::float8
		FROM pg_stat_database s JOIN pg_database d ON d.oid = s.datid WHERE NOT d.datistemplate`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var db string
		var commit, rollback, hit, read, deadlocks, temp float64
		if err := rows.Scan(&db, &commit, &rollback, &hit, &read, &deadlocks, &temp); err != nil {
			return err
		}
		b.Put(pgTx, commit, db, "committed")
		b.Put(pgTx, rollback, db, "rolled_back")
		b.Put(pgBlocks, hit, db, "memory")
		b.Put(pgBlocks, read, db, "disk")
		b.Put(pgDeadlocks, deadlocks, db)
		b.Put(pgTemp, temp, db)
	}
	return rows.Err()
}

// tables reads sizes, which means looking at every file, so less often.
func (p *postgres) tables(ctx context.Context, b *metrics.Batch) error {
	if !p.here() {
		return nil
	}
	c, err := p.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer c.Close(context.WithoutCancel(ctx))
	rows, err := c.Query(ctx, `SELECT datname, pg_database_size(oid)::float8 FROM pg_database WHERE NOT datistemplate AND datallowconn ORDER BY datname`)
	if err != nil {
		return err
	}
	var names []string
	var name string
	var size float64
	if _, err := pgx.ForEachRow(rows, []any{&name, &size}, func() error {
		names = append(names, name)
		b.Put(pgSize, size, name)
		return nil
	}); err != nil {
		return err
	}
	var bad errs
	for _, db := range names {
		if db != "postgres" {
			bad.add(p.of(ctx, b, db))
		}
	}
	return bad.err()
}

func (p *postgres) of(ctx context.Context, b *metrics.Batch, db string) error {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	c, err := p.open(ctx, "'"+db+"'")
	if err != nil {
		return err
	}
	defer c.Close(context.WithoutCancel(ctx))
	var alive, dead float64
	if err := c.QueryRow(ctx, `SELECT coalesce(sum(n_live_tup), 0)::float8, coalesce(sum(n_dead_tup), 0)::float8 FROM pg_stat_user_tables`).Scan(&alive, &dead); err != nil {
		return err
	}
	b.Put(pgLive, alive, db, "live")
	b.Put(pgLive, dead, db, "dead")
	rows, err := c.Query(ctx, `SELECT relname, pg_total_relation_size(relid)::float8 AS size FROM pg_stat_user_tables ORDER BY size DESC, relname LIMIT 20`)
	if err != nil {
		return err
	}
	var table string
	var size float64
	_, err = pgx.ForEachRow(rows, []any{&table, &size}, func() error {
		b.Put(pgTableSize, size, db, table)
		return nil
	})
	return err
}
