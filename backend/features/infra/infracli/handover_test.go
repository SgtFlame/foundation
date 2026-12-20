package infracli

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
)

// bootstrapFiles is what infra deploy leaves in the bootstrap's
// configuration (forge 23d-3): an account, a site and one host pool.
func bootstrapFiles(t *testing.T) map[string]string {
	t.Helper()
	doc := infra.Document{
		Accounts:  []infra.Account{{ID: "azure", Name: "azure", Provider: "azure", Connection: "bootstrap-conn"}},
		Sites:     []infra.Site{{ID: "westus2", Name: "westus2", Account: "azure", Region: "westus2"}},
		HostPools: []infra.HostPool{{ID: "main", Site: "westus2", Size: "Standard_D2as_v7", Count: 1}},
	}
	files, ps := infra.Export(doc)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	return files
}

// TestReshapeNamesAdoptedRecords: a hand-over's configuration names the
// records infra adopt made, so a plan against them has nothing to do, and
// reshaping again changes nothing.
func TestReshapeNamesAdoptedRecords(t *testing.T) {
	names := []string{"vault", "nats", "postgres", "axiom"}
	files, err := Reshape(bootstrapFiles(t), map[string]string{"azure": "prod-conn"}, map[string][]string{"westus2": names})
	if err != nil {
		t.Fatal(err)
	}
	doc, ps := infra.Import(files)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	if doc.Accounts[0].Connection != "prod-conn" {
		t.Fatalf("connection %q", doc.Accounts[0].Connection)
	}
	reg := extensions.NewRegistry()
	infra.Contribute(reg, func() infra.Deps { return infra.Deps{} })
	desired, kinds := infra.Expand(reg, doc)
	spec := AdoptSpec{Site: "westus2", Pool: "main", Index: 1, Instances: names}
	var got, want []string
	for _, r := range desired {
		switch r.Kind {
		case infra.KindInstance:
			got = append(got, infra.RecordID(r.ID))
		case infra.KindHost:
			if infra.RecordID(r.ID) != spec.HostRecord() {
				t.Fatalf("host %s, adopted %s", infra.RecordID(r.ID), spec.HostRecord())
			}
		}
	}
	for _, n := range names {
		want = append(want, spec.InstanceRecord(n))
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("instances %v, adopted %v", got, want)
	}
	// What exists is what is desired (the VM by its provider name, the
	// instances by their records): nothing to do.
	plan := infra.Plan(desired, kinds, infra.Actual{Resources: desired})
	if len(plan.Steps) > 0 || len(plan.Refusals) > 0 {
		t.Fatalf("plan %+v", plan)
	}
	again, err := Reshape(files, map[string]string{"azure": "prod-conn"}, map[string][]string{"westus2": names})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, files) {
		t.Fatalf("a second reshape changed the files")
	}
}

func TestReshapeRefuses(t *testing.T) {
	files := bootstrapFiles(t)
	if _, err := Reshape(files, map[string]string{"nope": "c"}, nil); err == nil {
		t.Fatal("an unknown account was accepted")
	}
	if _, err := Reshape(files, nil, map[string][]string{"east": {"vault"}}); err == nil {
		t.Fatal("an unknown site was accepted")
	}
	if _, err := Reshape(files, nil, map[string][]string{"westus2": {"bad_name"}}); err == nil {
		t.Fatal("a bad name was accepted")
	}
	if _, err := parseContainers([]string{"westus2"}); err == nil {
		t.Fatal("--containers without = was accepted")
	}
}

func TestWriteFolderRoundTrip(t *testing.T) {
	dir := t.TempDir()
	files := bootstrapFiles(t)
	if err := WriteFolder(dir, files); err != nil {
		t.Fatal(err)
	}
	back, err := infra.ReadFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, files) {
		t.Fatalf("read back %v", back)
	}
	if err := WriteFolder(dir, map[string]string{"../x.yaml": "a: 1"}); err == nil {
		t.Fatal("a file outside the folder was written")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "x.yaml")); err == nil {
		t.Fatal("x.yaml was written outside")
	}
}
