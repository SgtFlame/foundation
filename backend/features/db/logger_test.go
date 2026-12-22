package db

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

// A slow or failed query is logged with its SQL and never with a value.
func TestSlowQueryHidesValues(t *testing.T) {
	var out bytes.Buffer
	old, was := slog.Default(), slowQuery
	t.Cleanup(func() { slog.SetDefault(old); slowQuery = was })
	if err := logging.Setup(&out, "json", slog.LevelInfo); err != nil {
		t.Fatal(err)
	}
	type Person struct {
		ID    uint64 `gorm:"primaryKey"`
		Email string `gorm:"uniqueIndex"`
	}
	gdb, err := Open(WithPath(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&Person{}); err != nil {
		t.Fatal(err)
	}
	const secret = "ada@example.com"
	if err := gdb.Create(&Person{ID: 1, Email: secret}).Error; err != nil {
		t.Fatal(err)
	}
	out.Reset()

	var p Person
	gdb.WithContext(context.Background()).Where("email = ?", secret).First(&p)
	if out.Len() != 0 {
		t.Errorf("a quick query was logged: %s", out.String())
	}
	slowQuery = time.Nanosecond
	gdb.Where("email = ?", secret).First(&p)
	if got := out.String(); !strings.Contains(got, "email = ") || !strings.Contains(got, `"level":"warn"`) || !strings.Contains(got, "duration") {
		t.Errorf("the slow query was logged as %s", got)
	}
	slowQuery = time.Hour
	if err := gdb.Create(&Person{ID: 2, Email: secret}).Error; err == nil {
		t.Fatal("the same address twice was accepted")
	}
	if !strings.Contains(out.String(), "a query failed") {
		t.Errorf("the failed query was not logged: %s", out.String())
	}
	if strings.Contains(out.String(), secret) {
		t.Errorf("a value was logged: %s", out.String())
	}
}
