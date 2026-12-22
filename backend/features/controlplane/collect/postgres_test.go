package collect

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestPostgres runs on a real one, as its superuser:
// FOUNDATION_TEST_POSTGRES=postgres://… (as features/db's tests).
func TestPostgres(t *testing.T) {
	url := os.Getenv("FOUNDATION_TEST_POSTGRES")
	if url == "" {
		t.Skip("FOUNDATION_TEST_POSTGRES is not set")
	}
	admin, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(t.Context())
	do := func(sql string) {
		t.Helper()
		if _, err := admin.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	do(`DROP ROLE IF EXISTS axiomd_test`)
	do(`CREATE ROLE axiomd_test LOGIN PASSWORD 'x' IN ROLE pg_monitor`)
	do(`DROP TABLE IF EXISTS collect_secret`)
	do(`CREATE TABLE collect_secret AS SELECT g, repeat('x', 100) AS word FROM generate_series(1, 50000) g`)
	do(`ANALYZE collect_secret`)
	defer do(`DROP ROLE axiomd_test`)
	defer do(`DROP TABLE collect_secret`)

	c := admin.Config()
	pg := &postgres{m: &Machine{Root: "/x", Postgres: "host=" + c.Host + " port=" + strconv.Itoa(int(c.Port)) + " user=axiomd_test password=x"}}
	got, err := read(t, pg.activity)
	if err != nil {
		t.Fatal(err)
	}
	if got[`axiom_postgres_connections{type="active"}`] == "" || got["axiom_postgres_connections_limit"] == "0" ||
		got[`axiom_postgres_transactions_total{database="`+c.Database+`",outcome="committed"}`] == "" || got["axiom_postgres_wal_bytes_total"] == "" {
		t.Errorf("%v", got)
	}
	got, err = read(t, pg.tables)
	if err != nil {
		t.Fatal(err)
	}
	size, _ := number(got[`axiom_postgres_table_size_bytes{database="`+c.Database+`",table="collect_secret"}`])
	if c.Database != "postgres" && size < 5e6 {
		t.Errorf("the table's size is %v in %v", size, got)
	}
	if _, err := pg.conn.Exec(t.Context(), `SELECT * FROM collect_secret`); c.Database == "postgres" && (err == nil || !strings.Contains(err.Error(), "permission denied")) {
		t.Errorf("the role reads rows: %v", err)
	}
	// It connects again after PostgreSQL dropped it
	do(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'axiomd_test'`)
	if _, err := read(t, pg.activity); err == nil {
		t.Error("the dropped connection gave figures")
	}
	if _, err := read(t, pg.activity); err != nil {
		t.Errorf("it did not connect again: %v", err)
	}
}
