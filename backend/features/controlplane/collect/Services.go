package collect

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var (
	vaultAnswers = metrics.Read("axiom_vault_answers", "1 while Vault answers at all.")
	vaultSealed  = metrics.Read("axiom_vault_sealed", "1 while Vault is sealed, so nothing can read a secret.")
	vaultTook    = metrics.Read("axiom_vault_answer_seconds", "How long Vault took to say how it is.")

	nginxConns    = metrics.Read("axiom_nginx_connections", "Connections to the front door (type: active, reading, writing, waiting).", "type")
	nginxRequests = metrics.Read("axiom_nginx_requests_total", "Requests the front door has taken.")
	siteRequests  = metrics.Counter("axiom_site_requests_total", "Requests to each web address, by the answer's class (status: 2xx, 3xx, 4xx, 5xx, 1xx for live connections that ended).", "site", "status")
	siteSeconds   = metrics.Histogram("axiom_site_request_seconds", "How long each web address took to answer; live connections are left out.", "site")

	certLeft = metrics.Read("axiom_certificate_left_seconds", "Time until each web address's certificate ends; below 0 it has ended.", "site")

	backupAge   = metrics.Read("axiom_backup_age_seconds", "Time since the last good backup was begun.")
	backupOK    = metrics.Read("axiom_backup_ok", "1 when the last backup worked, 0 when it failed.")
	backupSize  = metrics.Read("axiom_backup_size_bytes", "Size of what the last backup copied.")
	backupPause = metrics.Read("axiom_backup_pause_seconds", "How long the last backup held Axiom up.")

	storeSize    = metrics.Read("axiom_store_size_bytes", "Disk used by the monitoring stores (type: logs, metrics).", "type")
	storeFree    = metrics.Read("axiom_store_free_bytes", "Space left on the disk of the monitoring stores (type: logs, metrics).", "type")
	storeIn      = metrics.Read("axiom_store_received_total", "Log records and samples taken in (type: logs, metrics).", "type")
	storeDropped = metrics.Read("axiom_store_dropped_total", "Log records and samples the stores threw away: malformed, too old, or past the limit of series (type: logs, metrics).", "type")
	storeSeries  = metrics.Read("axiom_store_series", "Different series seen in the last hour; past 20,000 new ones are dropped.")
)

var client = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func get(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err == nil && resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("%s answers %d", url, resp.StatusCode)
	}
	return string(raw), err
}

var vaultAddress = regexp.MustCompile(`(?m)^\s*address\s*=\s*"([^"]+)"`)

// vault asks a Vault on this machine how it is, which needs no token.
func (m *Machine) vault(ctx context.Context, b *metrics.Batch) error {
	conf, err := m.read("/etc/vault.d/vault.hcl")
	if err != nil {
		return nil // no Vault here
	}
	f := vaultAddress.FindStringSubmatch(conf)
	if f == nil {
		return fmt.Errorf("vault.hcl names no address")
	}
	scheme := "http://"
	if strings.Contains(conf, "tls_cert_file") {
		scheme = "https://"
	}
	at := time.Now()
	text, err := get(ctx, scheme+strings.Replace(f[1], "0.0.0.0", "127.0.0.1", 1)+"/v1/sys/seal-status")
	b.Bool(vaultAnswers, err == nil)
	if err != nil {
		return err
	}
	b.Put(vaultTook, time.Since(at).Seconds())
	var s struct{ Sealed bool }
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		return err
	}
	b.Bool(vaultSealed, s.Sealed)
	return nil
}

// NginxStatus is where nginx tells its connections, on its own machine.
const NginxStatus = "http://127.0.0.1:8099/"

var nginxStatus = NginxStatus // replaced in tests

func (m *Machine) nginx(ctx context.Context, b *metrics.Batch) error {
	if !m.here("/etc/nginx/conf.d/axiom-status.conf") {
		return nil // no nginx of ours here
	}
	m.follow()
	text, err := get(ctx, nginxStatus)
	if err != nil {
		return err
	}
	// Active connections: 3 \n server accepts handled requests \n 10 10 25 \n
	// Reading: 0 Writing: 1 Waiting: 2
	f := strings.Fields(text)
	if len(f) < 16 {
		return fmt.Errorf("nginx's status is not understood")
	}
	for i, t := range map[int]string{2: "active", 11: "reading", 13: "writing", 15: "waiting"} {
		if v, ok := number(f[i]); ok {
			b.Put(nginxConns, v, t)
		}
	}
	if v, ok := number(f[9]); ok {
		b.Put(nginxRequests, v)
	}
	return nil
}

// follow counts nginx's requests from now on, from the journal its access
// log goes to. The log that is kept is shipped elsewhere (package ship),
// which may be behind; this is not.
func (m *Machine) follow() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Root != "" || m.following {
		return
	}
	m.following = true
	go func() {
		for {
			cmd := exec.Command("journalctl", "--identifier=nginx", "--output=cat", "--follow", "--lines=0", "--no-pager", "--quiet")
			if out, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
				countRequests(out)
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
			time.Sleep(5 * time.Second)
		}
	}()
}

// access is a line of the log format nginx_logs writes (Forge's
// scripts/deploy/host/lib.sh): it ends in the status, the bytes sent, the
// time taken and the address's name in nginx's configuration, which unlike
// the Host header a visitor cannot make up.
var access = regexp.MustCompile(`" ([1-5])\d\d \d+ ([0-9.]+) (\S+)$`)

func countRequests(r io.Reader) {
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadString('\n')
		if f := access.FindStringSubmatch(strings.TrimSpace(line)); f != nil {
			siteRequests.Inc(f[3], f[1]+"xx")
			if took, ok := number(f[2]); ok && f[1] != "1" {
				siteSeconds.Observe(took, f[3])
			}
		}
		if err != nil {
			return
		}
	}
}

var certFile = regexp.MustCompile(`(?m)^\s*ssl_certificate\s+([^;\s]+)\s*;`)

// certificates reads the ones nginx uses.
func (m *Machine) certificates(_ context.Context, b *metrics.Batch) error {
	confs, _ := filepath.Glob(m.path("/etc/nginx/sites-enabled/*"))
	unlocked, _ := filepath.Glob(m.path("/run/axiom/nginx/*.conf")) // written by Forge's axiom-unlock
	confs = append(confs, unlocked...)
	var bad errs
	seen := map[string]bool{}
	for _, c := range confs {
		rel, err := filepath.Rel(filepath.Join("/", m.Root), c)
		if err != nil {
			continue
		}
		text, err := m.read(rel)
		bad.add(err)
		for _, f := range certFile.FindAllStringSubmatch(text, -1) {
			if seen[f[1]] {
				continue
			}
			seen[f[1]] = true
			raw, err := m.read(f[1])
			if err != nil {
				bad.add(err)
				continue
			}
			block, _ := pem.Decode([]byte(raw)) // the site's own comes first
			if block == nil {
				bad.add(fmt.Errorf("%s holds no certificate", f[1]))
				continue
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				bad.add(fmt.Errorf("%s: %w", f[1], err))
				continue
			}
			name := cert.Subject.CommonName
			if len(cert.DNSNames) > 0 {
				name = cert.DNSNames[0]
			}
			b.Put(certLeft, time.Until(cert.NotAfter).Seconds(), name)
		}
	}
	return bad.err()
}

// backups reads what the last run of the host's backup left (forge 23d-7).
func (m *Machine) backups(_ context.Context, b *metrics.Batch) error {
	const last = "/var/lib/axiom-backup/last.json"
	if !m.here(last) {
		return nil
	}
	text, err := m.read(last)
	if err != nil {
		return err
	}
	var r struct {
		OK           bool
		PauseSeconds float64
		Bytes        float64
		LastGoodAt   *time.Time
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return err
	}
	b.Bool(backupOK, r.OK)
	if r.LastGoodAt != nil {
		b.Put(backupAge, time.Since(*r.LastGoodAt).Seconds())
	}
	if r.OK {
		b.Put(backupSize, r.Bytes)
		b.Put(backupPause, r.PauseSeconds)
	}
	return nil
}

// Replaced in tests.
var storeURLs = map[string]string{"metrics": "http://127.0.0.1:8428/metrics", "logs": "http://127.0.0.1:9428/metrics"}

// stores reads the two monitoring databases' own figures where they run.
func (m *Machine) stores(ctx context.Context, b *metrics.Batch) error {
	var bad errs
	for _, t := range []string{"metrics", "logs"} {
		if !m.here("/etc/systemd/system/victoria-" + t + ".service") {
			continue
		}
		text, err := get(ctx, storeURLs[t])
		if err != nil {
			bad.add(err)
			continue
		}
		size, free, in, dropped, series := 0.0, 0.0, 0.0, 0.0, -1.0
		samples(text, func(name string, l map[string]string, v float64) {
			switch name {
			case "vm_data_size_bytes":
				size += v
			case "vl_compressed_data_size_bytes":
				size += v
			case "vl_data_size_bytes":
				if l["type"] == "indexdb" {
					size += v
				}
			case "vm_free_disk_space_bytes", "vl_free_disk_space_bytes":
				free = v
			case "vm_rows_inserted_total", "vl_rows_ingested_total":
				in += v
			case "vm_rows_ignored_total", "vl_rows_dropped_total":
				dropped += v
			case "vm_hourly_series_limit_current_series":
				series = v
			}
		})
		b.Put(storeSize, size, t)
		b.Put(storeFree, free, t)
		b.Put(storeIn, in, t)
		b.Put(storeDropped, dropped, t)
		if series >= 0 {
			b.Put(storeSeries, series)
		}
	}
	return bad.err()
}
