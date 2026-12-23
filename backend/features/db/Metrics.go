package db

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
	"gorm.io/gorm"
)

// Queries as GORM runs them (forge 72b-2), by table and kind (operation:
// create, query, update, delete, row, raw). Their times are spread by kind
// and summed by table: both together would be thousands of series. Never
// the SQL, which the log has when a query is slow.
var (
	statements   = metrics.Counter("axiom_database_statements_total", "Queries run, by how they ended (outcome: ok or failed).", "table", "operation", "outcome")
	statementLen = metrics.Histogram("axiom_database_statement_seconds", "How long queries took.", "operation")
	tableTime    = metrics.Counter("axiom_database_table_seconds_total", "The time queries took together, by table.", "table")
	rowsTouched  = metrics.Counter("axiom_database_rows_total", "Rows read and written by queries.", "table", "operation")

	poolConns = metrics.Read("axiom_database_pool_connections", "Connections this process has open to a database (type: busy or idle).", "database", "type")
	poolWaits = metrics.Read("axiom_database_pool_waits_total", "Times a query had to wait for a free connection.", "database")
	poolWait  = metrics.Read("axiom_database_pool_wait_seconds_total", "The time queries waited for a free connection, together.", "database")
)

var pools struct {
	sync.Mutex
	by map[string]*sql.DB
}

// Collect reads the connections of the databases this process has open.
func Collect(b *metrics.Batch) {
	pools.Lock()
	defer pools.Unlock()
	for name, d := range pools.by {
		s := d.Stats()
		b.Put(poolConns, float64(s.InUse), name, "busy")
		b.Put(poolConns, float64(s.Idle), name, "idle")
		b.Put(poolWaits, float64(s.WaitCount), name)
		b.Put(poolWait, s.WaitDuration.Seconds(), name)
	}
}

// measure measures every query gdb runs from now on.
func measure(gdb *gorm.DB, name string) error {
	if d, err := gdb.DB(); err == nil {
		pools.Lock()
		if pools.by == nil {
			pools.by = map[string]*sql.DB{}
		}
		pools.by[name] = d
		pools.Unlock()
	}
	return gdb.Use(measuring{})
}

// stepName says a query as a step of a slow request.
func stepName(operation, table string) string {
	if table == "other" {
		table = "another table"
	}
	switch operation {
	case "create":
		return "write to " + table
	case "update":
		return "change " + table
	case "delete":
		return "delete from " + table
	case "query", "row":
		return "read " + table
	}
	return operation + " on " + table
}

// measuring is the GORM plugin.
type measuring struct{}

const startedKey = "axiom:started"

func (measuring) Name() string { return "axiom:measuring" }

func (measuring) Initialize(gdb *gorm.DB) error {
	before := func(tx *gorm.DB) { tx.InstanceSet(startedKey, time.Now()) }
	after := func(operation string) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			v, ok := tx.InstanceGet(startedKey)
			if !ok || tx.DryRun {
				return
			}
			began := v.(time.Time)
			took := time.Since(began).Seconds()
			name := tx.Statement.Table
			if e := tx.Statement.TableExpr; e != nil {
				name = e.SQL // "orders AS o", where Table is only "o"
			}
			table := TableLabel(name)
			outcome := "ok"
			if tx.Error != nil && !errors.Is(tx.Error, gorm.ErrRecordNotFound) {
				outcome = "failed"
			}
			statements.Inc(table, operation, outcome)
			metrics.Note(tx.Statement.Context, metrics.KindDatabase, stepName(operation, table), began, outcome)
			statementLen.Observe(took, operation)
			tableTime.Add(took, table)
			if n := tx.Statement.RowsAffected; n > 0 {
				rowsTouched.Add(float64(n), table, operation)
			}
		}
	}
	c := gdb.Callback()
	const b, a = "axiom:before", "axiom:after"
	return errors.Join(
		c.Create().Before("*").Register(b, before), c.Create().After("*").Register(a, after("create")),
		c.Query().Before("*").Register(b, before), c.Query().After("*").Register(a, after("query")),
		c.Update().Before("*").Register(b, before), c.Update().After("*").Register(a, after("update")),
		c.Delete().Before("*").Register(b, before), c.Delete().After("*").Register(a, after("delete")),
		c.Row().Before("*").Register(b, before), c.Row().After("*").Register(a, after("row")),
		c.Raw().Before("*").Register(b, before), c.Raw().After("*").Register(a, after("raw")),
	)
}

var (
	plainTable = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	recTable   = regexp.MustCompile(`^rec_[0-9]`)
)

// TableLabel is a table as a label: the tables records are kept in, one or
// more for each type of each tenant, are one, and SQL that names no single
// table is "other".
func TableLabel(table string) string {
	table, _, _ = strings.Cut(strings.Trim(table, "\"` "), " ")
	switch {
	case recTable.MatchString(table):
		return "records"
	case plainTable.MatchString(table):
		return table
	}
	return "other"
}
