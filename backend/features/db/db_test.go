package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type note struct {
	Model
	Title string
}

func TestMigrateAssignsTSID(t *testing.T) {
	gdb, err := Open(WithPath(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gdb, &note{}); err != nil {
		t.Fatal(err)
	}

	a, b := note{Title: "a"}, note{Title: "b"}
	if err := gdb.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&b).Error; err != nil {
		t.Fatal(err)
	}
	if a.ID == 0 || b.ID <= a.ID {
		t.Fatalf("IDs %d, %d are not increasing TSIDs", a.ID, b.ID)
	}

	var got note
	if err := gdb.First(&got, b.ID).Error; err != nil || got.Title != "b" {
		t.Fatalf("read back %+v, %v", got, err)
	}

	keep := note{Model: Model{ID: 42}, Title: "fixed"}
	if err := gdb.Create(&keep).Error; err != nil || keep.ID != 42 {
		t.Fatalf("preset ID became %d, %v", keep.ID, err)
	}
}

// TestPostgres opens the PostgreSQL server FOUNDATION_TEST_POSTGRES names
// (forge 23d-5): a fresh schema per Open, and a database that does not sort
// in the C collation refused.
func TestPostgres(t *testing.T) {
	url := os.Getenv(TestPostgresEnv)
	if url == "" {
		t.Skip("set " + TestPostgresEnv + " to a PostgreSQL URL to run")
	}
	a, err := Open(WithPath(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(WithPath(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if Dialect(a) != "postgres" {
		t.Fatalf("dialect %q", Dialect(a))
	}
	if pool, err := a.DB(); err != nil || pool.Stats().MaxOpenConnections != maxConnections {
		t.Fatalf("a pool without a limit takes every connection the server has: %v", err)
	}
	type thing struct {
		Model
		Name string
	}
	if err := a.AutoMigrate(&thing{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Create(&thing{Name: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	if b.Migrator().HasTable(&thing{}) {
		t.Fatal("two Opens share a schema")
	}
	if u, ok := strings.CutSuffix(url, "/ftest"); ok {
		if _, err := Open(WithPath(u + "/wrong")); err == nil || !strings.Contains(err.Error(), "collation") {
			t.Fatalf("a database in another collation: %v", err)
		}
	}
}
