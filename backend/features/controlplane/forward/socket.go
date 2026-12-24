package forward

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"
)

// Socket is where a host's forwarder takes its table, in a directory only
// it and root may enter.
const Socket = "/run/axiomd-forward/forward.sock"

type request struct {
	// Table is the new one; nil only asks for the states.
	Table *Table `json:"table,omitempty"`
}

type answer struct {
	Error  string  `json:"error,omitempty"`
	States []State `json:"states"`
}

// Serve takes tables on a socket until ctx ends.
func (f *Forwarder) Serve(ctx context.Context, socket string) error {
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	go func() { <-ctx.Done(); _ = ln.Close() }()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			var q request
			if err := json.NewDecoder(c).Decode(&q); err != nil {
				return
			}
			a := answer{}
			if q.Table != nil {
				if err := f.Apply(*q.Table); err != nil {
					a.Error = err.Error()
				}
			}
			a.States = f.States()
			_ = json.NewEncoder(c).Encode(a)
		}()
	}
}

func ask(ctx context.Context, socket string, q request) ([]State, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	if err := json.NewEncoder(c).Encode(q); err != nil {
		return nil, err
	}
	var a answer
	if err := json.NewDecoder(c).Decode(&a); err != nil {
		return nil, err
	}
	if a.Error != "" {
		return a.States, errors.New(a.Error)
	}
	return a.States, nil
}

// Set gives a host's forwarder its table and says how each forward does.
func Set(ctx context.Context, socket string, t Table) ([]State, error) {
	return ask(ctx, socket, request{Table: &t})
}

// States asks a host's forwarder how each forward does.
func States(ctx context.Context, socket string) ([]State, error) {
	return ask(ctx, socket, request{})
}
