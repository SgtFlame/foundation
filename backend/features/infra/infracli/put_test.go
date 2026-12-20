package infracli

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/infra"
)

func TestParseSets(t *testing.T) {
	item, err := ParseSets("main", []string{"inboundPorts=443/tcp,51820/udp", "count=2", "requiresVms=true"}, []string{"image"})
	if err != nil {
		t.Fatal(err)
	}
	if item["inboundPorts"] != "443/tcp,51820/udp" || item["count"] != float64(2) || item["requiresVms"] != true || item["image"] != nil {
		t.Fatalf("item = %v", item)
	}
	if _, ok := item["image"]; !ok {
		t.Fatal("an unset field is left out")
	}
	for _, bad := range [][]string{{"count"}, {"=2"}, {"id=x"}} {
		if _, err := ParseSets("main", bad, nil); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	if _, err := ParseSets("", nil, nil); err == nil {
		t.Error("no id was taken")
	}
}

// TestChangeKeepsOtherFields: a change lays its fields over the draft's
// item, so a deploy run later keeps the ports a put set, and a put twice
// changes nothing.
func TestChangeKeepsOtherFields(t *testing.T) {
	pollEvery = time.Millisecond
	f := &fakeLive{}
	spec := HostSpec{Account: "azure", Provider: "azure", Connection: "c1", Site: "westus2", Region: "westus2", Pool: "main", Size: "Standard_D2as_v7", Image: "ubuntu-24.04", Count: 1}
	if _, err := Deploy(context.Background(), f, spec, true, time.Minute, io.Discard); err != nil {
		t.Fatal(err)
	}
	put := func() []string {
		f.commands = nil
		item, _ := ParseSets("main", []string{"inboundPorts=443/tcp,51820/udp"}, nil)
		if _, err := Change(context.Background(), f, "", []Item{{Kind: "hostPools", Item: item}}, "Close SSH", false, time.Minute, io.Discard); err != nil {
			t.Fatal(err)
		}
		return f.commands
	}
	if got := strings.Join(put(), " "); got != "infra.config.put infra.config.commit infra.plan" {
		t.Fatalf("a put sent %s", got)
	}
	want := infra.HostPool{ID: "main", Site: "westus2", Size: "Standard_D2as_v7", Image: "ubuntu-24.04", Count: 1, InboundPorts: "443/tcp,51820/udp"}
	if f.cfg.Draft.HostPools[0] != want {
		t.Fatalf("pool = %+v", f.cfg.Draft.HostPools[0])
	}
	if got := strings.Join(put(), " "); got != "infra.plan" {
		t.Fatalf("a second put sent %s", got)
	}
	f.commands = nil
	if _, err := Deploy(context.Background(), f, spec, false, time.Minute, io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.cfg.Draft.HostPools[0].InboundPorts != "443/tcp,51820/udp" {
		t.Fatalf("deploy dropped the ports: %+v", f.cfg.Draft.HostPools[0])
	}
}
