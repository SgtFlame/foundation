package db

import (
	"context"
	"errors"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var log = logging.In("db")

// slowQuery is how long a query may take before it is logged.
var slowQuery = 200 * time.Millisecond

// queryLog is GORM's logger as our own records (forge 72a-1): a slow or
// failed query is a warning with its SQL, its duration and its rows, and
// never its values, since records are stored and values are customers' data.
type queryLog struct{}

func (l queryLog) LogMode(logger.LogLevel) logger.Interface { return l }

func (queryLog) Info(context.Context, string, ...any) {}
func (queryLog) Warn(ctx context.Context, msg string, args ...any) {
	log.Warn(ctx, "db: "+msg, args...)
}
func (queryLog) Error(ctx context.Context, msg string, args ...any) {
	log.Warn(ctx, "db: "+msg, args...)
}

// ParamsFilter leaves a query's values out of what Trace is given.
func (queryLog) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

func (queryLog) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	took := time.Since(begin)
	failed := err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, context.Canceled)
	if !failed && took < slowQuery {
		return
	}
	sql, rows := fc()
	l := log.With("sql", sql, "rows", rows, "duration", took.Milliseconds())
	if failed {
		l.Warn(ctx, "a query failed: %s", reason(err))
		return
	}
	l.Warn(ctx, "a query took %d ms", took.Milliseconds())
}

// reason is an error's text without the value PostgreSQL quotes in one it
// cannot read (class 22, data exceptions).
func reason(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && len(pg.Code) == 5 && pg.Code[:2] == "22" {
		return "a value PostgreSQL does not accept (SQLSTATE " + pg.Code + ")"
	}
	return err.Error()
}
