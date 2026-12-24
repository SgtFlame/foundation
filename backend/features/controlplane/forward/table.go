// Package forward passes connections on a host's ports to the containers
// beside it (forge 23g-1): a listener per port and a copy each way, the
// bytes untouched. A port goes to one container, or to several by the name
// a TLS client asks for, read from its first message without decrypting.
//
// It is a process of its own (axiomd forward), so that restarting the host
// daemon drops no connection. The daemon hands it the whole table over a
// socket (Set); it applies the difference at once, and keeps the table on
// disk to start from while NATS is down.
package forward

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

var log = logging.In("controlplane").Tags("forward")

// The modes.
const (
	// TCP: every connection on the port goes to one container.
	TCP = "tcp"
	// TLSName: the container is chosen by the server name the client asks
	// for; the container does the TLS.
	TLSName = "tlsName"
)

// The limits of a forward that names none.
const (
	DefaultConnections = 1000
	DefaultPerAddress  = 100
)

// Forward is one port, or one name on a port, going to a container.
type Forward struct {
	ID   string `json:"id"`
	Port int    `json:"port"`
	Mode string `json:"mode"`
	// ServerName is the name in TLSName mode.
	ServerName string `json:"serverName,omitempty"`
	// Target is the container's address and port. Empty is one that is not
	// known now: the port listens and what connects is closed.
	Target string `json:"target"`
	// ProxyHeader sends the client's address first, as the PROXY protocol's
	// first version has it, for services that read it.
	ProxyHeader bool `json:"proxyHeader,omitempty"`
	// AllowFrom are the networks that may connect; everyone when empty.
	AllowFrom []string `json:"allowFrom,omitempty"`
	// The most connections at once, together and of one address.
	MaxConnections int `json:"maxConnections,omitempty"`
	MaxPerAddress  int `json:"maxPerAddress,omitempty"`
}

// Table is everything a host forwards.
type Table struct {
	Forwards []Forward `json:"forwards"`
}

// The states of a forward.
const (
	Listening = "listening"
	Failed    = "failed"
)

// State is how a forward does.
type State struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Message says why it failed, or what went wrong at its container last.
	Message     string `json:"message,omitempty"`
	Connections int    `json:"connections"`
}

// Name is a server name as it is compared.
func Name(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

// Network reads an address or a network in CIDR notation.
func Network(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return p, fmt.Errorf("%q is not a network, such as 10.99.0.0/24", s)
	}
	return p.Masked(), nil
}

// Check says what is wrong with a table: each forward by itself, and two
// that want the same port, which only differing names in TLSName mode may.
func (t Table) Check() error {
	var errs []error
	ids, ports, names := map[string]bool{}, map[int]string{}, map[string]string{}
	for _, f := range t.Forwards {
		bad := func(format string, a ...any) {
			errs = append(errs, fmt.Errorf("forward %s: "+format, append([]any{f.ID}, a...)...))
		}
		if f.ID == "" || ids[f.ID] {
			bad("needs an id of its own")
		}
		ids[f.ID] = true
		if f.Port < 1 || f.Port > 65535 {
			bad("%d is not a port", f.Port)
		}
		if f.Target != "" {
			if a, err := netip.ParseAddrPort(f.Target); err != nil || a.Port() == 0 {
				bad("%q is not an address and port", f.Target)
			}
		}
		for _, n := range f.AllowFrom {
			if _, err := Network(n); err != nil {
				bad("%v", err)
			}
		}
		if f.MaxConnections < 0 || f.MaxPerAddress < 0 {
			bad("a limit cannot be below 0")
		}
		switch f.Mode {
		case TCP:
		case TLSName:
			key := fmt.Sprintf("%d %s", f.Port, Name(f.ServerName))
			if Name(f.ServerName) == "" {
				bad("needs the server name it is for")
			} else if other, ok := names[key]; ok {
				bad("%s on port %d is already forward %s", Name(f.ServerName), f.Port, other)
			}
			names[key] = f.ID
		default:
			bad("there is no mode %q: tcp or tlsName", f.Mode)
		}
		if other, ok := ports[f.Port]; ok && (f.Mode != TLSName || !strings.HasPrefix(other, TLSName)) {
			bad("port %d is already forward %s", f.Port, strings.TrimPrefix(other[strings.Index(other, " "):], " "))
		} else if !ok {
			ports[f.Port] = f.Mode + " " + f.ID
		}
	}
	return errors.Join(errs...)
}

// load reads the kept table; none is an empty one.
func load(file string) (Table, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return Table{}, nil
	}
	if err != nil {
		return Table{}, err
	}
	var t Table
	return t, json.Unmarshal(raw, &t)
}

// keep writes the table whole: a crash leaves the old or the new one.
func keep(file string, t Table) error {
	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".forwards-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
