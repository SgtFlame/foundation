package db

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/SgtFlame/foundation/backend/features/metrics/metricstest"
)

type measuredThing struct {
	ID   uint64
	Name string
}

func TestQueriesAreMeasured(t *testing.T) {
	gdb, err := Open(WithPath(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&measuredThing{}); err != nil {
		t.Fatal(err)
	}
	before := metricstest.Read(t)
	gdb.Create(&[]measuredThing{{1, "a"}, {2, "b"}, {3, "c"}})
	var all []measuredThing
	gdb.Find(&all)
	var none measuredThing
	gdb.First(&none, 99) // not found is not a failure
	gdb.Where("nonsense = 1").Find(&all)
	gdb.Table("measured_things AS m").Find(&all)
	gdb.Exec("DELETE FROM measured_things")
	now := metricstest.Read(t)
	for series, want := range map[string]float64{
		`axiom_database_statements_total{table="measured_things",operation="create",outcome="ok"}`:    1,
		`axiom_database_statements_total{table="measured_things",operation="query",outcome="ok"}`:     3,
		`axiom_database_statements_total{table="measured_things",operation="query",outcome="failed"}`: 1,
		`axiom_database_statements_total{table="other",operation="raw",outcome="ok"}`:                 1,
		`axiom_database_rows_total{table="measured_things",operation="create"}`:                       3,
		`axiom_database_rows_total{table="measured_things",operation="query"}`:                        6,
	} {
		if got := now.Since(before, series); got != want {
			t.Errorf("%s grew by %v, want %v", series, got, want)
		}
	}
	var b metrics.Batch
	Collect(&b)
	if b.Len() < 4 {
		t.Errorf("no figures of the connections")
	}
}

func TestTableLabel(t *testing.T) {
	for in, want := range map[string]string{
		"apps_apps": "apps_apps", "rec_1_7234": "records", "rec_1_7234_tags": "records", "apps_apps AS a": "apps_apps",
		`"apps_apps"`: "apps_apps", "": "other", "(SELECT 1) x": "other", "recipes": "recipes",
	} {
		if got := TableLabel(in); got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}
