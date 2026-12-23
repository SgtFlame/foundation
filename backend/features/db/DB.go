package db

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Option configures the database opened by Open.
type Option func(*config)

type config struct {
	path     string
	password string
}

// WithPath sets the SQLite database file; ":memory:" opens a private in-memory
// database. A PostgreSQL URL (postgres://user@host:5432/name?sslmode=…, forge
// 23d-5) opens that database instead; give its password with WithPassword,
// never in the URL, which is a command-line flag.
func WithPath(path string) Option {
	return func(c *config) {
		c.path = path
	}
}

// WithPassword is a PostgreSQL database's password (from Vault's bootstrap
// bundle or the environment); a password in the URL is used only without it.
func WithPassword(password string) Option {
	return func(c *config) {
		c.password = password
	}
}

// IsPostgres tells whether a path given to WithPath names a PostgreSQL
// database.
func IsPostgres(path string) bool {
	return strings.HasPrefix(path, "postgres://") || strings.HasPrefix(path, "postgresql://")
}

// Dialect is the open database's dialect: "sqlite" or "postgres". SQL
// that differs between them asks it (usage's buckets, forge 23d-5).
func Dialect(gdb *gorm.DB) string { return gdb.Dialector.Name() }

// TestPostgresEnv names the PostgreSQL server tests run on instead of
// SQLite: when it is set, every Open of a SQLite path opens a schema of that
// server named after the path (the same path, the same schema, so a test
// that reopens a file finds its rows; ":memory:" a fresh one each time), so
// a feature's tests run unchanged on PostgreSQL (forge 23d-5). Its database
// must sort in the C collation. Never set it for serve.
const TestPostgresEnv = "FOUNDATION_TEST_POSTGRES"

// Open opens the relational database, SQLite by default at
// ~/.foundation/foundation.db, creating its directory if needed, or the
// PostgreSQL database a URL names.
func Open(opts ...Option) (*gorm.DB, error) {
	c := config{path: DefaultPath()}
	for _, opt := range opts {
		opt(&c)
	}
	if IsPostgres(c.path) {
		return openPostgres(c.path, c.password, "")
	}
	if url := os.Getenv(TestPostgresEnv); url != "" {
		b := make([]byte, 6)
		if c.path == ":memory:" {
			_, _ = rand.Read(b)
		} else {
			sum := sha256.Sum256([]byte(c.path))
			copy(b, sum[:])
		}
		return openPostgres(url, "", "t_"+hex.EncodeToString(b))
	}

	dsn := "file::memory:?_pragma=foreign_keys(1)"
	if c.path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
			return nil, err
		}
		// A transaction takes its turn to write when it begins, where
		// busy_timeout applies: one that read first and then wrote was
		// refused at once when another had written in between (forge 099-034)
		dsn = c.path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	}

	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: queryLog{}})
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", c.path, err)
	}
	return gdb, measure(gdb, strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path)))
}

// DefaultPath is ~/.foundation/foundation.db, or the same under the temp
// directory when there is no home directory.
func DefaultPath() string {
	base, err := os.UserHomeDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, ".foundation", "foundation.db")
}

// openPostgres opens a PostgreSQL database, in schema when one is given
// (made first), and refuses one whose collation is not C: records' sort
// tokens and keyset cursors compare bytes, as the KV indexes do (Records.md
// › *Built in slice 52*), and SQLite always does.
func openPostgres(url, password, schema string) (*gorm.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("db: the PostgreSQL URL: %w", err)
	}
	if password != "" {
		cfg.Password = password
	}
	where := cfg.Host + "/" + cfg.Database
	if schema != "" {
		boot, err := gorm.Open(postgres.New(postgres.Config{Conn: stdlib.OpenDB(*cfg)}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			return nil, fmt.Errorf("db: open %s: %w", where, err)
		}
		err = boot.Exec(`CREATE SCHEMA IF NOT EXISTS "` + schema + `"`).Error
		if sql, e := boot.DB(); e == nil {
			_ = sql.Close()
		}
		if err != nil {
			return nil, fmt.Errorf("db: making schema %s on %s: %w", schema, where, err)
		}
		cfg.RuntimeParams["search_path"] = schema
	}
	gdb, err := gorm.Open(postgres.New(postgres.Config{Conn: stdlib.OpenDB(*cfg)}), &gorm.Config{Logger: queryLog{}})
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", where, err)
	}
	var collation string
	if err := gdb.Raw(`SELECT datcollate FROM pg_database WHERE datname = current_database()`).Scan(&collation).Error; err != nil {
		return nil, fmt.Errorf("db: reading %s's collation: %w", where, err)
	}
	if collation != "C" && collation != "POSIX" {
		return nil, fmt.Errorf("db: %s sorts in the %q collation; make it with LC_COLLATE 'C' (CREATE DATABASE … TEMPLATE template0 LC_COLLATE 'C' LC_CTYPE 'C.UTF-8')", where, collation)
	}
	pool, err := gdb.DB()
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", where, err)
	}
	pool.SetMaxOpenConns(maxConnections)
	pool.SetMaxIdleConns(maxConnections)
	pool.SetConnMaxIdleTime(idleConnection)
	return gdb, measure(gdb, cfg.Database)
}

// maxConnections is how many connections one process opens to a PostgreSQL
// database; who comes when all are in use waits for one. A server allows
// 100 by default, a process opens two databases, and tools, backups and
// monitoring need some too. Without a limit twenty people at work took them
// all, and with Go's own limit of two idle ones nearly every query opened a
// connection (forge 72f-2). A query must not wait on another connection
// while its own transaction is open.
const maxConnections = 32

// idleConnection is how long a connection nobody uses is kept.
const idleConnection = 5 * time.Minute
