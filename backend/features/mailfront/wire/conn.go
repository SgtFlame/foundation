package wire

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	pieceSize = 128 << 10
	hEnd      = "End"  // the sender's end is over
	hPing     = "Ping" // is the other end there?
)

// alive is how often each end asks whether the other is there, and
// answered how long one piece may take: a slow phone reads slowly.
var (
	alive    = 20 * time.Second
	answered = 5 * time.Minute
)

// join gives one end of a session: what comes on in is read from the
// connection, and what is written to it goes to out. A pipe in between
// gives it a connection's deadlines.
func join(nc *nats.Conn, in, out string) (net.Conn, error) {
	mine, wire := net.Pipe()
	came, over := make(chan *nats.Msg, 2), make(chan struct{})
	// gone ends once there is nobody at the other end
	gone, lost := context.WithCancel(context.Background())
	var once sync.Once
	end := func() { once.Do(func() { close(over); _ = wire.Close() }) }
	sub, err := nc.Subscribe(in, func(m *nats.Msg) {
		switch {
		case m.Header.Get(hPing) != "":
			_ = m.Respond(nil)
		default:
			select {
			case came <- m:
			case <-over:
			default: // more than one piece at once: not ours
				end()
			}
		}
	})
	if err != nil {
		lost()
		return nil, err
	}
	send := func(h nats.Header, data []byte, wait time.Duration) error {
		ctx, done := context.WithTimeout(gone, wait)
		defer done()
		_, err := nc.RequestMsgWithContext(ctx, &nats.Msg{Subject: out, Header: h, Data: data})
		return err
	}
	go func() { // from the other end
		defer end()
		for {
			select {
			case m := <-came:
				if m.Header.Get(hEnd) != "" {
					_ = m.Respond(nil)
					lost()
					return
				}
				if _, err := wire.Write(m.Data); err != nil {
					return
				}
				_ = m.Respond(nil)
			case <-over:
				return
			}
		}
	}()
	go func() { // to the other end
		defer lost()
		defer func() { _ = sub.Unsubscribe() }()
		defer end()
		buf := make([]byte, pieceSize)
		for {
			n, err := wire.Read(buf)
			if n > 0 {
				if send(nil, buf[:n], answered) != nil {
					return
				}
			}
			if err != nil { // closed here: tell the other end
				_ = send(nats.Header{hEnd: {"1"}}, nil, alive)
				return
			}
		}
	}()
	go func() {
		t := time.NewTicker(alive)
		defer t.Stop()
		for missed := 0; ; {
			select {
			case <-gone.Done():
				return
			case <-t.C:
				err := send(nats.Header{hPing: {"1"}}, nil, alive)
				if missed++; err == nil {
					missed = 0
				}
				if missed == 3 {
					lost()
					end()
					return
				}
			}
		}
	}()
	return mine, nil
}
