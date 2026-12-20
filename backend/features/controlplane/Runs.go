package controlplane

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Runs (forge 23e-5a): an infraRun record is a person's request to run a
// signed script on hosts and instances. StartRuns sends it; the CTL
// events of its requests (ids RunRequest) fold back into the run and into
// an infraRunMachine record per machine the script reports on.

const (
	EntityRun        = "infraRun"
	EntityRunMachine = "infraRunMachine"
)

// Run statuses.
const (
	RunRequested = "requested"
	RunRunning   = "running"
	RunDone      = "done"
	RunFailed    = "failed"
	RunRefused   = "refused"
)

// EventPrefix starts a script's structured output line: ::axiom and a JSON
// object, MachineEvent.
const EventPrefix = "::axiom "

// MachineEvent is what a structured line says about one machine; fields
// left out leave the card as it was.
type MachineEvent struct {
	Machine     string    `json:"machine"`
	Order       *int      `json:"order,omitempty"`
	Phase       string    `json:"phase,omitempty"`
	Progress    *int      `json:"progress,omitempty"`
	Package     *Package  `json:"package,omitempty"`  // one more package
	Packages    []Package `json:"packages,omitempty"` // the whole list
	Held        []Package `json:"held,omitempty"`
	NeedsReboot *bool     `json:"needsReboot,omitempty"`
	Message     string    `json:"message,omitempty"`
	Line        string    `json:"line,omitempty"`
}

// Package is an upgraded, upgradable or held package.
type Package struct {
	Name string `json:"name"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	Why  string `json:"why,omitempty"`
}

// RunRequest is the request id of a run on one target.
func RunRequest(run string, t ctl.Target) string { return "run-" + run + "-" + t.Key() }

// runOf is the run a CTL event's request belongs to.
func runOf(e ctl.Event) (string, bool) {
	rest, ok := strings.CutPrefix(e.Request, "run-")
	if !ok || e.Verb != "script" {
		return "", false
	}
	run, ok := strings.CutSuffix(rest, "-"+e.Target.Key())
	return run, ok && run != ""
}

// maxRunLines and maxMachineLines are how many output lines are kept.
const (
	maxRunLines     = 50
	maxMachineLines = 20
)

// StartRuns sends every requested run: the process whose status change
// commits (expect: the record's sequence) sends the script request to each
// target, so a run is sent once however many processes see it.
func StartRuns(ctx context.Context, d Deps) error {
	if err := d.Projections.Settle(ctx, features.RootTenantID, "records.record"); err != nil {
		return log.Wrap(err)
	}
	runs, err := all(ctx, d, EntityRun)
	if err != nil {
		return err
	}
	for id, r := range runs {
		if str(r, "status") != RunRequested {
			continue
		}
		if err := startRun(ctx, d, id, r); err != nil {
			return err
		}
	}
	return nil
}

func startRun(ctx context.Context, d Deps, id string, r map[string]json.RawMessage) error {
	refuse := func(msg string) error {
		return amend(ctx, d, EntityRun, id, "ctl-run-refused-"+id, func(map[string]json.RawMessage) map[string]any {
			return map[string]any{"status": RunRefused, "message": msg, "finishedAt": time.Now().UTC()}
		})
	}
	var targets []string
	_ = json.Unmarshal(r["targets"], &targets)
	var ts []ctl.Target
	for _, k := range targets {
		t, ok := ctl.TargetOfKey(k)
		if !ok {
			return refuse("the target " + k + " is not host.<id> or inst.<id>")
		}
		ts = append(ts, t)
	}
	if len(ts) == 0 {
		return refuse("the run names no target")
	}
	script, _, err := data.Get(rootArgs(ctx), d.Data, EntityScript, str(r, "script"))
	if err != nil {
		return log.Wrap(err)
	}
	if script == nil {
		return refuse("the script is gone")
	}
	hash := str(script, "hash")
	if hash == "" {
		why := str(script, "problem")
		if isTrue(script, "library") {
			why = "it is a library, which only other scripts include"
		}
		return refuse("the script is not signed: " + why)
	}
	args := map[string]any{}
	_ = json.Unmarshal(r["args"], &args)
	if isTrue(r, "dryRun") {
		args["dryRun"] = true
	}
	outcomes := map[string]string{}
	for _, k := range targets {
		outcomes[k] = "sent"
	}
	// Claim the run: only the process whose change commits sends it
	claim, _ := json.Marshal(map[string]any{"entity": EntityRun, "expect": data.Record(r).Seq(), "set": map[string]any{
		"status": RunRunning, "hash": hash, "startedAt": time.Now().UTC(), "outcomes": outcomes}})
	res := d.Bus.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: "ctl-run-start-" + id, Type: "record.update", Target: id, Args: claim, Actor: "controlplane"})
	if res.Common.Code >= 300 {
		return nil // another process claimed it, or it is gone
	}
	timeout := 0
	_ = json.Unmarshal(r["timeoutSeconds"], &timeout)
	a, _ := json.Marshal(map[string]any{"hash": hash, "args": args, "timeoutSeconds": timeout})
	actor := "controlplane"
	if by := strings.Trim(string(r[data.MetaCreatedBy]), `"`); by != "" && by != "0" {
		actor = "user:" + by
	}
	var failed []string
	for _, t := range ts {
		rep, err := d.Control.Send(ctx, t, ctl.Request{ID: RunRequest(id, t), Verb: "script", Args: a, Actor: actor, Request: "run-" + id})
		if err == nil && !rep.Accepted {
			err = log.Code("refused").Errorf("%s", rep.Error)
		}
		if err != nil {
			failed = append(failed, t.Key()+": "+err.Error())
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return amend(ctx, d, EntityRun, id, "ctl-run-unsent-"+id, func(cur map[string]json.RawMessage) map[string]any {
		out := map[string]string{}
		_ = json.Unmarshal(cur["outcomes"], &out)
		for _, f := range failed {
			k, _, _ := strings.Cut(f, ": ")
			out[k] = RunFailed
		}
		set := map[string]any{"outcomes": out, "message": strings.Join(failed, "; ")}
		if len(failed) == len(ts) {
			set["status"], set["finishedAt"] = RunRefused, time.Now().UTC()
		}
		return set
	})
}

// foldRunEvent folds a CTL event of a run's request; seq is its stream
// sequence, which keys the commands.
func foldRunEvent(ctx context.Context, d Deps, e ctl.Event, seq uint64) error {
	run, ok := runOf(e)
	if !ok {
		return nil
	}
	key := e.Target.Key()
	cmd := "ctl-run-event-" + strconv.FormatUint(seq, 10)
	switch e.Kind {
	case ctl.EventProgress:
		if raw, ok := strings.CutPrefix(e.Message, EventPrefix); ok {
			var m MachineEvent
			if json.Unmarshal([]byte(raw), &m) == nil && m.Machine != "" {
				return foldMachine(ctx, d, run, key, e.Seq, m, cmd)
			}
		}
		return amend(ctx, d, EntityRun, run, cmd, func(cur map[string]json.RawMessage) map[string]any {
			return map[string]any{"lines": appendLine(cur["lines"], key, e.Seq, e.Message, maxRunLines)}
		})
	case ctl.EventAccepted, ctl.EventDone, ctl.EventFailed:
		return amend(ctx, d, EntityRun, run, cmd, func(cur map[string]json.RawMessage) map[string]any {
			out := map[string]string{}
			_ = json.Unmarshal(cur["outcomes"], &out)
			if out[key] == RunDone || out[key] == RunFailed {
				return nil // finished before: a request reported again
			}
			set := map[string]any{}
			switch e.Kind {
			case ctl.EventAccepted:
				out[key] = RunRunning
			case ctl.EventDone:
				out[key] = RunDone
			case ctl.EventFailed:
				out[key] = RunFailed
				set["message"] = strings.TrimSpace(str(cur, "message") + "\n" + key + ": " + e.Message)
			}
			set["outcomes"] = out
			finished, failed := true, false
			for _, o := range out {
				finished = finished && (o == RunDone || o == RunFailed)
				failed = failed || o == RunFailed
			}
			if finished && str(cur, "status") == RunRunning {
				set["status"], set["finishedAt"] = RunDone, e.At
				if failed {
					set["status"] = RunFailed
				}
			}
			return set
		})
	}
	return nil
}

var machineName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// MachineRecord is a run's machine's record id.
func MachineRecord(run, machine string) string {
	return run + "_" + machineName.ReplaceAllString(machine, "-")
}

func foldMachine(ctx context.Context, d Deps, run, target string, seq int, m MachineEvent, cmd string) error {
	id := MachineRecord(run, m.Machine)
	set := func(cur map[string]json.RawMessage) map[string]any {
		s := map[string]any{}
		if m.Order != nil {
			s["order"] = *m.Order
		}
		if m.Phase != "" {
			s["phase"] = m.Phase
		}
		if m.Progress != nil {
			s["progress"] = min(max(*m.Progress, 0), 100)
		}
		if m.Packages != nil {
			s["packages"] = m.Packages
		}
		if m.Package != nil {
			var have []Package
			_ = json.Unmarshal(cur["packages"], &have)
			if i := slices.IndexFunc(have, func(p Package) bool { return p.Name == m.Package.Name }); i >= 0 {
				have[i] = *m.Package
			} else {
				have = append(have, *m.Package)
			}
			s["packages"] = have
		}
		if m.Held != nil {
			s["held"] = m.Held
		}
		if m.NeedsReboot != nil {
			s["needsReboot"] = *m.NeedsReboot
		}
		if m.Message != "" {
			s["message"] = m.Message
		}
		if m.Line != "" {
			s["lines"] = appendLine(cur["lines"], target, seq, m.Line, maxMachineLines)
		}
		return s
	}
	r, _, err := data.Get(rootArgs(ctx), d.Data, EntityRunMachine, id)
	if err != nil {
		return log.Wrap(err)
	}
	if r == nil {
		values := set(nil)
		values["run"], values["target"], values["machine"] = run, target, m.Machine
		if _, ok := values["phase"]; !ok {
			values["phase"] = "waiting"
		}
		a, _ := json.Marshal(map[string]any{"entity": EntityRunMachine, "values": values})
		res := d.Bus.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: cmd, Type: "record.create", Target: id, Args: a, Actor: "controlplane"})
		if res.Common.Code < 300 {
			return nil
		}
		// made meanwhile by another event: change it instead
	}
	return amend(ctx, d, EntityRunMachine, id, cmd, set)
}

// appendLine adds an output line once (by target and number) and keeps
// the last n.
func appendLine(raw json.RawMessage, target string, seq int, line string, n int) []map[string]any {
	var lines []map[string]any
	_ = json.Unmarshal(raw, &lines)
	for _, l := range lines {
		if l["target"] == target && l["seq"] == float64(seq) {
			return lines
		}
	}
	lines = append(lines, map[string]any{"target": target, "seq": seq, "line": line})
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// amend changes a record from what it holds now: set reads it and gives
// the fields to change (nil for none), committed with the record's
// sequence as expect and tried again when another change came first. The
// change is keyed by id and the sequence it read, so a redelivered event
// changes nothing that is already there (set must be idempotent).
func amend(ctx context.Context, d Deps, entity, id, cmd string, set func(map[string]json.RawMessage) map[string]any) error {
	args := rootArgs(ctx)
	for try := 0; try < 5; try++ {
		r, _, err := data.Get(args, d.Data, entity, id)
		if err != nil {
			return log.Wrap(err)
		}
		if r == nil {
			return nil // gone, or a run the person deleted
		}
		s := set(r)
		changes := map[string]json.RawMessage{}
		for k, v := range s {
			raw, _ := json.Marshal(v)
			if string(r[k]) != string(raw) {
				changes[k] = raw
			}
		}
		if len(changes) == 0 {
			return nil
		}
		seq := data.Record(r).Seq()
		a, _ := json.Marshal(map[string]any{"entity": entity, "expect": seq, "set": changes})
		res := d.Bus.Execute(bus.Request{ServiceArgs: args, ID: cmd + "-" + strconv.FormatUint(seq, 10), Type: "record.update", Target: id, Args: a, Actor: "controlplane"})
		if res.Common.Code < 300 {
			return nil
		}
		if res.Common.ErrorCode != "record_changed" && !hasProblem(res.Problems, "record_changed") {
			return log.Code("report_refused").Errorf("cannot change %s %s: %s", entity, id, res.Common.Message)
		}
		_ = d.Projections.Settle(ctx, features.RootTenantID, "records.record")
	}
	return log.Code("report_refused").Errorf("%s %s kept changing", entity, id)
}

func hasProblem(ps []live.Problem, code string) bool {
	return slices.ContainsFunc(ps, func(p live.Problem) bool { return p.Code == code })
}
