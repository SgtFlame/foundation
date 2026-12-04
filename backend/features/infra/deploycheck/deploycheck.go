// Package deploycheck runs the Azure bootstrap
// (backend/scripts/deploy/azure-bootstrap.sh, forge 23d-1) in a stub
// environment: a fake az, ssh-keygen and connect command on the PATH that
// keep their world in files and record every call. It runs the bootstrap
// twice and reports what each run changed, so a test and Forge's
// deploy-check tool can tell that the second run changes nothing and that
// neither the administrator's password nor the service principal's secret
// reached a command line or the output.
package deploycheck

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed fakes
var fakes embed.FS

// Password is the administrator's password the check feeds the bootstrap,
// and Secret the service principal's secret the fake az makes.
const (
	Password = "deploy-check-password-1"
	Secret   = "SP-SECRET-1"
)

// Run is one run of the bootstrap.
type Run struct {
	Changes []string `json:"changes"` // the calls that changed something, in order
	Output  string   `json:"output"`
	Err     string   `json:"error,omitempty"`
}

// Report is what Check found.
type Report struct {
	Runs   []Run  `json:"runs"`
	Leaked bool   `json:"leaked"` // a secret was on a command line or in the output
	State  string `json:"state"`  // the azure.env the first run wrote
	// Connection is the fake connection's settings after the last run, a
	// key=value a line.
	Connection string `json:"connection"`
}

// OK tells whether both runs succeeded, the first changed something, the
// second nothing, and the secrets stayed off command lines.
func (r Report) OK() bool { return len(r.Problems()) == 0 }

// Problems are the reasons OK is false.
func (r Report) Problems() []string {
	var out []string
	for i, run := range r.Runs {
		if run.Err != "" {
			out = append(out, fmt.Sprintf("run %d failed: %s\n%s", i+1, run.Err, run.Output))
		}
	}
	if len(r.Runs) != 2 {
		return append(out, "the bootstrap did not run twice")
	}
	if len(r.Runs[0].Changes) == 0 {
		out = append(out, "the first run changed nothing")
	}
	if len(r.Runs[1].Changes) > 0 {
		out = append(out, "the second run changed: "+strings.Join(r.Runs[1].Changes, "; "))
	}
	if r.Leaked {
		out = append(out, "a secret was on a command line or in the output")
	}
	return out
}

// Check runs dir/azure-bootstrap.sh twice, with the given extra arguments,
// in a fresh stub world.
func Check(ctx context.Context, dir string, extra ...string) (Report, error) {
	script := filepath.Join(dir, "azure-bootstrap.sh")
	if _, err := os.Stat(script); err != nil {
		return Report{}, err
	}
	tmp, err := os.MkdirTemp("", "deploycheck")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return Report{}, err
	}
	entries, _ := fakes.ReadDir("fakes")
	for _, e := range entries {
		raw, _ := fakes.ReadFile("fakes/" + e.Name())
		if err := os.WriteFile(filepath.Join(bin, e.Name()), raw, 0o755); err != nil {
			return Report{}, err
		}
	}
	state := filepath.Join(tmp, "bootstrap")
	args := append([]string{"--admin", "tony", "--alert-email", "ops@example.com", "--connect-cmd", "connect", "--state", state}, extra...)
	argsLog := filepath.Join(tmp, "args")
	rep := Report{}
	for i := 1; i <= 2; i++ {
		changes := filepath.Join(tmp, fmt.Sprintf("changes%d", i))
		_ = os.WriteFile(changes, nil, 0o644)
		cmd := exec.CommandContext(ctx, "bash", append([]string{script}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_STATE="+filepath.Join(tmp, "state"),
			"FAKE_LOG="+changes, "FAKE_ARGS="+argsLog, "FAKE_PASSWORD="+Password, "BOOTSTRAP_TTY=/dev/null", "BOOTSTRAP_WAIT_SECONDS=0")
		cmd.Stdin = strings.NewReader(Password + "\n")
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		run := Run{}
		if err := cmd.Run(); err != nil {
			run.Err = err.Error()
		}
		run.Output = out.String()
		raw, _ := os.ReadFile(changes)
		for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if l != "" {
				run.Changes = append(run.Changes, strings.TrimPrefix(l, "+ "))
			}
		}
		if strings.Contains(run.Output, Password) || strings.Contains(run.Output, Secret) {
			rep.Leaked = true
		}
		if i == 1 {
			env, _ := os.ReadFile(filepath.Join(state, "azure.env"))
			rep.State = string(env)
		}
		rep.Runs = append(rep.Runs, run)
	}
	conn, _ := os.ReadFile(filepath.Join(tmp, "state", "conn-settings"))
	rep.Connection = string(conn)
	if raw, _ := os.ReadFile(argsLog); bytes.Contains(raw, []byte(Password)) || bytes.Contains(raw, []byte(Secret)) {
		rep.Leaked = true
	}
	if strings.Contains(rep.State, Secret) || strings.Contains(rep.State, Password) {
		rep.Leaked = true
	}
	return rep, nil
}
