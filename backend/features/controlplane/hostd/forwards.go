package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
	"github.com/SgtFlame/foundation/backend/features/controlplane/lxd"
)

// Forward is a port of the host going to an instance on it, as desired
// state names it: by the instance's record and its port.
type Forward struct {
	forward.Forward
	Instance   string `json:"instance"`
	TargetPort int    `json:"targetPort"`
}

// ForwardState is how a forward does, as the host's facts report it.
type ForwardState struct {
	State       string `json:"state"`
	Message     string `json:"message,omitempty"`
	Connections int    `json:"connections"`
}

// Forwards gives the machine's forwarder (axiomd forward) its table: the
// desired forwards with the address each instance has now. The addresses
// are looked at again every Every, since a restarted instance may get
// another.
type Forwards struct {
	LXD *lxd.Client
	// Socket is the forwarder's (forward.Socket).
	Socket string
	Every  time.Duration
	// Changed is told when a forward's state changed.
	Changed func()
	// Holder names the program that listens on a port ("" when unknown).
	Holder func(ctx context.Context, port int) string

	apply sync.Mutex
	mu    sync.Mutex
	known bool // desired state was read since the daemon started
	want  Desired
	last  map[string]string // the address each instance had last
	state map[string]ForwardState
}

// early takes the forwards out of the desired state, ahead of the LXD
// work, which may wait for a container for minutes.
func (h *Host) early(ctx context.Context, raw json.RawMessage) error {
	if raw == nil || h.Forwards == nil {
		return nil
	}
	var want Desired
	if err := json.Unmarshal(raw, &want); err != nil {
		return log.Wrap(err)
	}
	return h.Forwards.Set(ctx, want)
}

// Set makes the desired state's forwards what is forwarded.
func (f *Forwards) Set(ctx context.Context, want Desired) error {
	f.mu.Lock()
	f.known, f.want = true, want
	f.mu.Unlock()
	return f.sync(ctx)
}

// Run keeps the addresses current until ctx ends.
func (f *Forwards) Run(ctx context.Context) {
	every := f.Every
	if every == 0 {
		every = 10 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = f.sync(ctx) // said by the states
		}
	}
}

// States is how each forward does, by id.
func (f *Forwards) States() map[string]ForwardState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.state)
}

func (f *Forwards) sync(ctx context.Context) error {
	f.apply.Lock()
	defer f.apply.Unlock()
	f.mu.Lock()
	known, want := f.known, f.want
	f.mu.Unlock()
	if !known {
		return nil // the forwarder goes on with its kept table
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	state := map[string]ForwardState{}
	addresses, why := f.addresses(ctx, want)
	table := forward.Table{Forwards: []forward.Forward{}}
	for _, w := range want.Forwards {
		x := w.Forward
		x.Target = ""
		if a := addresses[w.Instance]; a != "" {
			x.Target = net.JoinHostPort(a, strconv.Itoa(w.TargetPort))
		}
		// Two people may have taken one port at once: the first keeps it
		next := forward.Table{Forwards: append(table.Forwards, x)}
		if err := next.Check(); err != nil {
			state[x.ID] = ForwardState{State: forward.Failed, Message: strings.TrimPrefix(err.Error(), "forward "+x.ID+": ")}
			continue
		}
		table = next
	}
	socket := f.Socket
	if socket == "" {
		socket = forward.Socket
	}
	states, err := forward.Set(ctx, socket, table)
	if missing := errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED); missing {
		if len(table.Forwards) == 0 {
			err = nil // nothing to forward, so none is needed
		} else {
			err = log.Code("no_forwarder").Errorf("the forwarder (axiomd-forward) does not run on this machine")
		}
	}
	if err != nil {
		for _, x := range table.Forwards {
			state[x.ID] = ForwardState{State: forward.Failed, Message: err.Error()}
		}
	}
	for _, s := range states {
		if err != nil {
			break
		}
		state[s.ID] = ForwardState{State: s.State, Message: s.Message, Connections: s.Connections}
	}
	for _, w := range want.Forwards {
		s := state[w.ID]
		if s.State == forward.Listening && addresses[w.Instance] == "" && why[w.Instance] != "" {
			s.Message = why[w.Instance]
		}
		if s.State == forward.Failed && strings.Contains(s.Message, "another program") {
			holder := f.Holder
			if holder == nil {
				holder = listener
			}
			if by := holder(ctx, w.Port); by != "" {
				s.Message = fmt.Sprintf("port %d is already used by %s on this machine", w.Port, by)
			}
		}
		state[w.ID] = s
	}
	f.mu.Lock()
	changed := len(state) != len(f.state)
	for id, s := range state {
		was, ok := f.state[id]
		changed = changed || !ok || was.State != s.State || was.Message != s.Message
	}
	f.state = state
	f.mu.Unlock()
	if changed && f.Changed != nil {
		f.Changed()
	}
	return err
}

// addresses are the instances' the forwards name, by record id, and why
// one has none. While LXD does not answer, the last known hold.
func (f *Forwards) addresses(ctx context.Context, want Desired) (map[string]string, map[string]string) {
	out, why := map[string]string{}, map[string]string{}
	if len(want.Forwards) == 0 {
		return out, why
	}
	all, err := f.LXD.Instances(ctx)
	if err != nil {
		return maps.Clone(f.last), why
	}
	byID, names := map[string]lxd.Instance{}, map[string]string{}
	for _, i := range all {
		if id := i.Config[KeyID]; id != "" {
			byID[id] = i
		}
	}
	for _, i := range want.Instances {
		names[i.ID] = i.Name
	}
	for _, w := range want.Forwards {
		id := w.Instance
		if out[id] != "" || why[id] != "" {
			continue
		}
		i, ok := byID[id]
		switch {
		case !ok && names[id] == "":
			why[id] = "its container is not on this machine"
		case !ok:
			why[id] = names[id] + " is not made yet"
		case !i.Running():
			why[id] = i.Name + " is not running"
		default:
			a, err := f.LXD.Address(ctx, i.Name)
			if err != nil {
				a = f.last[id]
			}
			if out[id] = a; a == "" {
				why[id] = i.Name + " has no address yet"
			}
		}
	}
	f.last = out
	return out, why
}

var ssUser = regexp.MustCompile(`users:\(\("([^"]+)"`)

// listener asks ss, which root sees every program with.
func listener(ctx context.Context, port int) string {
	out, err := exec.CommandContext(ctx, "ss", "-Hltnp", "sport = :"+strconv.Itoa(port)).Output()
	if err != nil {
		return ""
	}
	if m := ssUser.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}
