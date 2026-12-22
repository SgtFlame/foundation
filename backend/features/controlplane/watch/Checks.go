package watch

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Config is /etc/axiomd/watch.json, written by the deployment: it holds
// what this host should have running and no secret.
type Config struct {
	// Name is the deployment's, first in every subject.
	Name string `json:"name"`
	// MailFile holds the mail server's settings (Mail), on tmpfs.
	MailFile string `json:"mailFile"`
	// QuietFile holds the Unix time until which something is being
	// restarted on purpose; no such file, or a past time, is no quiet.
	QuietFile string  `json:"quietFile"`
	Checks    []Check `json:"checks"`
}

// Check is one thing looked at: exactly one of its kinds is set.
type Check struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Help is the command that usually puts it right.
	Help string `json:"help,omitempty"`
	// Logs is where its last lines are read from.
	Logs *Logs `json:"logs,omitempty"`

	// Container runs (LXD). With Command, the command also ends well
	// inside it; Command alone is run on the host.
	Container string   `json:"container,omitempty"`
	Command   []string `json:"command,omitempty"`
	// Nats is a NATS server's address (host:port) that greets as one.
	Nats string `json:"nats,omitempty"`
	// Vault is a Vault's address (http://host:port) that is unsealed.
	Vault string `json:"vault,omitempty"`
	// Ready is a server's bootstrap status that says ready, asked at Via
	// (host:port) instead of where its name points.
	Ready string `json:"ready,omitempty"`
	Via   string `json:"via,omitempty"`
	// Disk is a folder whose file system is under Over percent full.
	Disk string  `json:"disk,omitempty"`
	Over float64 `json:"over,omitempty"`
	// Backup is the file saying how the last backup went; the last good
	// one is under Hours old, or the file's own warnHours, which follows how
	// often backups are taken (forge 23d-7c). No such file is no backups.
	Backup string  `json:"backup,omitempty"`
	Hours  float64 `json:"hours,omitempty"`
}

// Logs names a unit's journal, in a container or on the host.
type Logs struct {
	Container string `json:"container,omitempty"`
	Unit      string `json:"unit"`
}

// LoadConfig reads and checks a config file.
func LoadConfig(path string) (Config, error) {
	var c Config
	raw, err := os.ReadFile(path)
	if err != nil {
		return c, err // the caller tells a missing one apart
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, log.Code("bad_watch").Wrapf(err, "%s", path)
	}
	seen := map[string]bool{}
	for _, k := range c.Checks {
		kinds := 0
		for _, is := range []bool{k.Container != "" || len(k.Command) > 0, k.Nats != "", k.Vault != "", k.Ready != "", k.Disk != "", k.Backup != ""} {
			if is {
				kinds++
			}
		}
		if k.ID == "" || k.Title == "" || seen[k.ID] || kinds != 1 || (k.Disk != "" && k.Over <= 0) || (k.Backup != "" && k.Hours <= 0) {
			return c, log.Code("bad_watch").Errorf("%s: the check %q needs an id of its own, a title and one thing to look at", path, k.ID)
		}
		seen[k.ID] = true
	}
	return c, nil
}

// run runs a program and gives its output, both kinds together.
func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

// look does one check. told says the check is already known to fail: a
// disk must then come well below its limit.
func (w *Watcher) look(ctx context.Context, k Check, told bool) error {
	switch {
	case k.Container != "" || len(k.Command) > 0:
		return w.command(ctx, k)
	case k.Nats != "":
		return greeting(ctx, k.Nats)
	case k.Vault != "":
		return unsealed(ctx, k.Vault)
	case k.Ready != "":
		return ready(ctx, k.Ready, k.Via)
	case k.Disk != "":
		return w.disk(k, told)
	}
	return w.backup(k)
}

func (w *Watcher) command(ctx context.Context, k Check) error {
	cmd := k.Command
	if k.Container != "" {
		on, err := w.Running(ctx, k.Container)
		if err != nil {
			return fmt.Errorf("LXD cannot say how the container %s is: %s", k.Container, line(err.Error()))
		}
		if !on {
			return fmt.Errorf("the container %s is not running", k.Container)
		}
		if len(cmd) == 0 {
			return nil
		}
		cmd = append([]string{"lxc", "exec", k.Container, "--"}, cmd...)
	}
	out, err := w.Exec(ctx, cmd[0], cmd[1:]...)
	if ctx.Err() != nil {
		return fmt.Errorf("no answer within %s", w.Limit)
	}
	if err != nil {
		if l := last(out); l != "" {
			return fmt.Errorf("%s", l)
		}
		return fmt.Errorf("the check failed (%s)", line(err.Error()))
	}
	return nil
}

func greeting(ctx context.Context, addr string) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("NATS does not answer at %s", addr)
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	l, _ := bufio.NewReader(conn).ReadString('\n')
	if !strings.HasPrefix(l, "INFO ") {
		return fmt.Errorf("what answers at %s is not NATS, or it is not ready", addr)
	}
	return nil
}

func unsealed(ctx context.Context, addr string) error {
	var s struct {
		Initialized bool `json:"initialized"`
		Sealed      bool `json:"sealed"`
	}
	if err := get(ctx, addr+"/v1/sys/seal-status", "", &s); err != nil {
		return fmt.Errorf("Vault does not answer: %w", err)
	}
	if s.Sealed || !s.Initialized {
		return fmt.Errorf("Vault is sealed")
	}
	return nil
}

func ready(ctx context.Context, url, via string) error {
	var s struct {
		State string `json:"state"`
	}
	if err := get(ctx, url, via, &s); err != nil {
		return err
	}
	if s.State != "ready" {
		return fmt.Errorf("the server says %q instead of ready", line(s.State))
	}
	return nil
}

// get reads a JSON answer, asked at via when given; the name in the
// address is still the one its certificate must hold.
func get(ctx context.Context, url, via string, into any) error {
	t := &http.Transport{DisableKeepAlives: true, Proxy: nil}
	if via != "" {
		t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, via)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Transport: t}).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s does not answer in time", url)
		}
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answers %s", url, res.Status)
	}
	if json.Unmarshal(raw, into) != nil {
		return fmt.Errorf("%s answers something else than expected", url)
	}
	return nil
}

// diskSlack is how many percent below its limit a full disk must come to
// count as put right.
const diskSlack = 3

func (w *Watcher) disk(k Check, told bool) error {
	total, free, err := w.Space(k.Disk)
	if err != nil || total == 0 {
		return fmt.Errorf("the disk at %s cannot be read", k.Disk)
	}
	limit := k.Over
	if told {
		limit -= diskSlack
	}
	if used := 100 * float64(total-free) / float64(total); used > limit {
		return fmt.Errorf("the disk is %.0f%% full, %.1f GB are free", used, float64(free)/1e9)
	}
	return nil
}

func (w *Watcher) backup(k Check) error {
	raw, err := os.ReadFile(k.Backup)
	if os.IsNotExist(err) {
		return nil
	}
	var b struct {
		LastGoodAt time.Time `json:"lastGoodAt"`
		Error      string    `json:"error"`
		WarnHours  float64   `json:"warnHours"`
	}
	if err != nil || json.Unmarshal(raw, &b) != nil {
		return fmt.Errorf("%s cannot be read", filepath.Base(k.Backup))
	}
	if b.LastGoodAt.IsZero() {
		return fmt.Errorf("no backup has succeeded yet: %s", line(b.Error))
	}
	if b.WarnHours > 0 {
		k.Hours = b.WarnHours
	}
	if age := w.Now().Sub(b.LastGoodAt); age > time.Duration(k.Hours*float64(time.Hour)) {
		why := ""
		if b.Error != "" {
			why = "; the last one failed: " + line(b.Error)
		}
		return fmt.Errorf("the last good backup is %.0f hours old%s", age.Hours(), why)
	}
	return nil
}

// lines are the last lines of a check's journal, secrets cut.
func (w *Watcher) lines(ctx context.Context, l *Logs) string {
	if l == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, w.Limit)
	defer cancel()
	cmd := []string{"journalctl", "--unit", l.Unit, "--lines", "20", "--no-pager", "--output", "short-iso", "--quiet"}
	if l.Container != "" {
		cmd = append([]string{"lxc", "exec", l.Container, "--"}, cmd...)
	}
	out, err := w.Exec(ctx, cmd[0], cmd[1:]...)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimSpace(redact(out)), "\n")
	for i, s := range all {
		if r := []rune(s); len(r) > 300 {
			all[i] = string(r[:300]) + "…"
		}
	}
	return strings.Join(all, "\n")
}

// line is a text's first line, short enough for a message.
func line(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// last is a text's last line that says something.
func last(s string) string {
	all := strings.Split(strings.TrimSpace(s), "\n")
	return line(all[len(all)-1])
}
