package collect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// read gives a batch's samples by series.
func read(t *testing.T, f func(context.Context, *metrics.Batch) error) (map[string]string, error) {
	t.Helper()
	var b metrics.Batch
	err := f(t.Context(), &b)
	return bySeries(b.Text(time.UnixMilli(1))), err
}

func bySeries(text []byte) map[string]string {
	out := map[string]string{}
	for l := range strings.Lines(string(text)) {
		l = strings.TrimSuffix(strings.TrimSpace(l), " 1")
		i := strings.LastIndexByte(l, ' ')
		out[l[:i]] = l[i+1:]
	}
	return out
}

func expect(t *testing.T, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s is %q, wanted %q", k, got[k], v)
		}
	}
}

func none(t *testing.T, got map[string]string, parts ...string) {
	t.Helper()
	for k := range got {
		for _, p := range parts {
			if strings.Contains(k, p) {
				t.Errorf("%s should not be there", k)
			}
		}
	}
}

func TestMachine(t *testing.T) {
	old := space
	defer func() { space = old }()
	space = func(path string) (fsSpace, error) {
		switch path {
		case mustAbs("testdata/host"):
			return fsSpace{size: 1000, free: 100, files: 50, filesFree: 20}, nil
		case mustAbs("testdata/host/mnt/big disk"):
			return fsSpace{size: 9000, free: 8000}, nil
		}
		return fsSpace{}, errors.New("no such mount " + path)
	}
	m := &Machine{Root: mustAbs("testdata/host")}
	got, err := read(t, m.machine)
	if err == nil || !strings.Contains(err.Error(), "/gone") {
		t.Errorf("a file system that cannot be asked: %v", err)
	}
	expect(t, got, map[string]string{
		`axiom_machine_cpu_seconds_total{type="user"}`:             "12",
		`axiom_machine_cpu_seconds_total{type="other"}`:            "0.3",
		`axiom_machine_cpu_seconds_total{type="idle"}`:             "900",
		`axiom_machine_cpus`:                                       "2",
		`axiom_machine_load{type="15m"}`:                           "0.59",
		`axiom_machine_memory_bytes{type="available"}`:             "2.048e+09",
		`axiom_machine_oom_kills_total`:                            "3",
		`axiom_machine_pressure_seconds_total{type="memory_some"}`: "1.5",
		`axiom_disk_free_bytes{mount="/"}`:                         "100",
		`axiom_disk_files_free{mount="/"}`:                         "20",
		`axiom_disk_free_bytes{mount="/mnt/big disk"}`:             "8000",
		`axiom_disk_read_bytes_total{device="sda"}`:                "1.024e+07",
		`axiom_disk_written_bytes_total{device="sda"}`:             "2.048e+07",
		`axiom_disk_busy_seconds_total{device="nvme0n1"}`:          "0.25",
		`axiom_network_received_bytes_total{device="eth0"}`:        "5000",
		`axiom_network_errors_total{device="eth0"}`:                "10",
	})
	none(t, got, "loop", "sda1", "veth", `"lo"`, "/snap", "storage-pools", "cpu_full", `files_free{mount="/mnt`)
}

func mustAbs(p string) string { a, _ := filepath.Abs(p); return a }

// The real machine these tests run on gives something for each.
func TestThisMachine(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("not Linux")
	}
	got, err := read(t, (&Machine{}).machine)
	if err != nil {
		t.Log(err)
	}
	if got["axiom_machine_cpus"] == "" || got[`axiom_machine_memory_bytes{type="available"}`] == "" {
		t.Errorf("%v", got)
	}
}

func TestContainers(t *testing.T) {
	raw, _ := os.ReadFile("testdata/lxd.txt")
	m := &Machine{Containers: func(context.Context) (string, error) { return string(raw), nil }}
	got, err := read(t, m.containers)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{
		`axiom_container_cpu_seconds_total{container="axiom",type="user"}`:       "150.5",
		`axiom_container_cpu_seconds_total{container="axiom",type="system"}`:     "20",
		`axiom_container_cpu_seconds_total{container="tenant a/w1",type="user"}`: "5",
		`axiom_container_memory_bytes{container="axiom",type="available"}`:       "3.221225472e+09",
		`axiom_container_oom_kills_total{container="axiom"}`:                     "1",
		`axiom_container_network_received_bytes_total{container="axiom"}`:        "1010",
		`axiom_container_disk_read_bytes_total{container="axiom"}`:               "4096",
	})
	if len(got) != 8 {
		t.Errorf("%d series: %v", len(got), got)
	}
}

func TestUnits(t *testing.T) {
	show, _ := os.ReadFile("testdata/units.txt")
	m := &Machine{
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			if args[0] == "show" {
				return string(show), nil
			}
			return "nats-server.service loaded failed failed NATS\n", nil
		},
		Health: func(context.Context) map[string]string {
			return map[string]string{"axiom-serve": "down: http 503", "gone": "down: not active"}
		},
	}
	got, err := read(t, m.units)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{
		`axiom_up{unit="axiom-serve"}`:                  "0", // it runs, and its check fails
		`axiom_unit_restarts_total{unit="axiom-serve"}`: "2",
		`axiom_unit_memory_bytes{unit="axiom-serve"}`:   "7.340032e+08",
		`axiom_up{unit="axiom-unlock"}`:                 "1",
		`axiom_up{unit="nats-server"}`:                  "0",
		`axiom_up{unit="gone"}`:                         "0",
		`axiom_units_failed`:                            "1",
	})
	none(t, got, "gate", "vault", `memory_bytes{unit="axiom-unlock"`, `uptime_seconds{unit="nats-server"`)
	m.Health = nil
	if got, _ := read(t, m.units); got[`axiom_up{unit="axiom-serve"}`] != "1" {
		t.Error("a running unit without checks is up")
	}
}

func TestPackages(t *testing.T) {
	root := t.TempDir()
	put(t, root, "/usr/bin/apt-get", "")
	put(t, root, "/var/run/reboot-required", "")
	m := &Machine{Root: root, Run: func(context.Context, string, ...string) (string, error) {
		return "Reading...\nInst openssl [3.0.13-0ubuntu3] (3.0.13-0ubuntu3.4 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])\nInst curl [8] (9 Ubuntu:24.04/noble-updates [amd64])\nConf curl (9)\n", nil
	}}
	got, err := read(t, m.packages)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{`axiom_packages_waiting{type="security"}`: "1", `axiom_packages_waiting{type="other"}`: "1", `axiom_restart_needed`: "1"})
}

func put(t *testing.T, root, path, text string) {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVault(t *testing.T) {
	sealed := "true"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sys/seal-status" {
			t.Errorf("asked %s", r.URL.Path)
		}
		fmt.Fprintf(w, `{"type":"azurekeyvault","initialized":true,"sealed":%s}`, sealed)
	}))
	conf, _ := os.ReadFile("testdata/vault/etc/vault.d/vault.hcl")
	root := t.TempDir()
	put(t, root, "/etc/vault.d/vault.hcl", strings.Replace(string(conf), "VAULT", strings.TrimPrefix(srv.URL, "http://"), 1))
	m := &Machine{Root: root}
	got, err := read(t, m.vault)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{"axiom_vault_answers": "1", "axiom_vault_sealed": "1"})
	sealed = "false"
	got, _ = read(t, m.vault)
	expect(t, got, map[string]string{"axiom_vault_sealed": "0"})
	srv.Close()
	got, err = read(t, m.vault)
	if err == nil || got["axiom_vault_answers"] != "0" || got["axiom_vault_sealed"] != "" {
		t.Errorf("a Vault that is away: %v %v", got, err)
	}
}

func TestNginx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "Active connections: 291 \nserver accepts handled requests\n 16630948 16630946 31070465 \nReading: 6 Writing: 179 Waiting: 106 \n")
	}))
	defer srv.Close()
	old := nginxStatus
	defer func() { nginxStatus = old }()
	nginxStatus = srv.URL
	got, err := read(t, (&Machine{Root: mustAbs("testdata/host")}).nginx)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{
		`axiom_nginx_connections{type="active"}`: "291", `axiom_nginx_connections{type="waiting"}`: "106", `axiom_nginx_requests_total`: "3.1070465e+07",
	})
}

func TestRequests(t *testing.T) {
	countRequests(strings.NewReader(`1.2.3.4 evil.example "GET /a HTTP/2.0" 200 12 0.010 axiom.example.com
1.2.3.4 axiom.example.com "GET /api/v1/live HTTP/1.1" 101 99999 3600.5 axiom.example.com
1.2.3.4 axiom.example.com "GET /b HTTP/2.0" 502 12 1.5 axiom.example.com
1.2.3.4 axiom.example.com "GET /" 404 0 1 fake.example HTTP/1.1" 404 12 0.001 www.example.com
connect() failed (111: Connection refused) while connecting to upstream
`))
	var b metrics.Batch
	b.Live()
	got := bySeries(b.Text(time.UnixMilli(1)))
	expect(t, got, map[string]string{
		`axiom_site_requests_total{site="axiom.example.com",status="2xx"}`: "1",
		`axiom_site_requests_total{site="axiom.example.com",status="1xx"}`: "1",
		`axiom_site_requests_total{site="axiom.example.com",status="5xx"}`: "1",
		`axiom_site_requests_total{site="www.example.com",status="4xx"}`:   "1",
		`axiom_site_request_seconds_count{site="axiom.example.com"}`:       "2",
	})
	none(t, got, "evil", "fake")
}

func TestCertificates(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"axiom.example.com", "www.example.com"}, NotAfter: time.Now().Add(48 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	put(t, root, "/run/tls/full.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	put(t, root, "/etc/nginx/sites-enabled/a", "server {\n  ssl_certificate     /run/tls/full.pem;\n  ssl_certificate_key /run/tls/key.pem;\n}\n")
	put(t, root, "/run/axiom/nginx/b.conf", "server {\n  ssl_certificate /run/tls/full.pem;\n}\nserver {\n  ssl_certificate /run/tls/gone.pem;\n}\n")
	got, err := read(t, (&Machine{Root: root}).certificates)
	if err == nil || !strings.Contains(err.Error(), "gone.pem") {
		t.Errorf("a missing certificate: %v", err)
	}
	left, _ := number(got[`axiom_certificate_left_seconds{site="axiom.example.com"}`])
	if len(got) != 1 || left < 47*3600 || left > 48*3600 {
		t.Errorf("%v", got)
	}
}

func TestBackups(t *testing.T) {
	got, err := read(t, (&Machine{Root: mustAbs("testdata/host")}).backups)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{"axiom_backup_ok": "0"})
	if got["axiom_backup_age_seconds"] == "" {
		t.Error("the last good one's age is missing")
	}
	none(t, got, "size", "pause")
	if got, err := read(t, (&Machine{Root: t.TempDir()}).backups); len(got) > 0 || err != nil {
		t.Errorf("no backups set up: %v %v", got, err)
	}
}

func TestStores(t *testing.T) {
	old := storeURLs
	defer func() { storeURLs = old }()
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer srv.Close()
	storeURLs = map[string]string{"metrics": srv.URL + "/victoria-metrics.txt", "logs": srv.URL + "/victoria-logs.txt"}
	root := t.TempDir()
	put(t, root, "/etc/systemd/system/victoria-metrics.service", "")
	put(t, root, "/etc/systemd/system/victoria-logs.service", "")
	got, err := read(t, (&Machine{Root: root}).stores)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, got, map[string]string{
		`axiom_store_size_bytes{type="metrics"}`:     "1200",
		`axiom_store_received_total{type="metrics"}`: "300",
		`axiom_store_dropped_total{type="metrics"}`:  "7",
		`axiom_store_series`:                         "42",
		`axiom_store_size_bytes{type="logs"}`:        "550",
		`axiom_store_received_total{type="logs"}`:    "12",
		`axiom_store_free_bytes{type="logs"}`:        "5.6e+10",
	})
}

// One collector that hangs, one that panics and one that is not here keep
// nothing back from the others.
func TestCollect(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	m := &Machine{jobs: []*job{
		{name: "test_good", run: func(_ context.Context, b *metrics.Batch) error { b.Put(cpus, 4); return nil }},
		{name: "test_panics", run: func(_ context.Context, b *metrics.Batch) error { b.Put(uptime, 9); panic("odd file") }},
		{name: "test_rare", every: time.Hour, run: func(_ context.Context, b *metrics.Batch) error { b.Put(unitsFailed, 1); return nil }},
		{name: "test_hangs", run: func(context.Context, *metrics.Batch) error { <-hang; return nil }},
	}}
	at := time.Now()
	for i := range 2 {
		var b metrics.Batch
		m.Collect(t.Context(), &b)
		expect(t, bySeries(b.Text(time.UnixMilli(1))), map[string]string{"axiom_machine_cpus": "4", "axiom_machine_uptime_seconds": "9", "axiom_units_failed": "1"})
		if i == 0 && time.Since(at) < Limit {
			t.Error("it did not wait for the slow one")
		}
	}
	if time.Since(at) > 2*Limit {
		t.Error("the second time waited for the one still running")
	}
	var b metrics.Batch
	b.Live()
	expect(t, bySeries(b.Text(time.UnixMilli(1))), map[string]string{
		`axiom_collect_errors_total{type="test_panics"}`: "2", `axiom_collect_errors_total{type="test_hangs"}`: "1",
	})
}
