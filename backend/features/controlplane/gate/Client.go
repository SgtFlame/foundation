package gate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nuid"
)

// URL stands for the gate in a logging.Target: no address on a network,
// since Transport sends its requests over NATS.
const URL = "http://monitor"

// Put sends a daemon's gzipped records (ctl.MonitorLogs) or samples
// (ctl.MonitorMetrics) and gives the database's status and text. NATS
// refuses it for any machine but the one nc's user is.
func Put(ctx context.Context, nc *nats.Conn, t ctl.Target, what string, zipped []byte) (int, string, error) {
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	m := nats.NewMsg(t.MonitorPut(what))
	m.Header.Set(hEncoding, "gzip")
	m.Data = zipped
	resp, err := nc.RequestMsgWithContext(ctx, m)
	if err != nil {
		return 0, "", err
	}
	status, err := strconv.Atoi(resp.Header.Get(hStatus))
	if err != nil {
		return 0, "", errors.New("the gate's answer has no status")
	}
	return status, string(resp.Data), nil
}

// Transport carries the server's HTTP requests to the databases over
// NATS, so what speaks to a VictoriaLogs of its own (logging, logsservice)
// speaks to the deployment's unchanged. It is not Ready until Use gives it
// a connection to the control account, which serve makes some way into its
// start.
type Transport struct {
	mu sync.Mutex
	nc *nats.Conn
}

// Use gives it the connection.
func (t *Transport) Use(nc *nats.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nc = nc
}

func (t *Transport) conn() *nats.Conn {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.nc
}

// Ready implements logging.Via.
func (t *Transport) Ready() bool { return t.conn() != nil }

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	nc := t.conn()
	if nc == nil {
		return nil, log.Code("not_ready").Errorf("the server is not connected to the monitoring gate yet")
	}
	id := nuid.Next()
	sub, err := nc.SubscribeSync(outPrefix + id)
	if err != nil {
		return nil, log.Wrap(err)
	}
	// a long answer waits here for its reader rather than losing pieces
	_ = sub.SetPendingLimits(-1, -1)
	m := &nats.Msg{Subject: serverSubject, Reply: outPrefix + id, Data: body, Header: nats.Header{
		hMethod: {req.Method}, hURI: {req.URL.RequestURI()},
		hType: {req.Header.Get(hType)}, hEncoding: {req.Header.Get(hEncoding)},
	}}
	if err := nc.PublishMsg(m); err != nil {
		_ = sub.Unsubscribe()
		return nil, log.Wrap(err)
	}
	ctx, stop := context.WithCancel(req.Context())
	r := &pieces{ctx: ctx, stop: stop, nc: nc, sub: sub, id: id}
	go r.stay()
	first, err := r.next()
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	status, err := strconv.Atoi(first.Header.Get(hStatus))
	if err != nil {
		_ = r.Close()
		return nil, errors.New("the gate's answer has no status")
	}
	resp := &http.Response{
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), StatusCode: status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{}, Body: r, ContentLength: -1, Request: req,
	}
	if ct := first.Header.Get(hType); ct != "" {
		resp.Header.Set(hType, ct)
	}
	return resp, nil
}

// pieces is an answer's body.
type pieces struct {
	ctx  context.Context
	stop context.CancelFunc
	nc   *nats.Conn
	sub  *nats.Subscription
	id   string
	seq  int
	left []byte
	end  error       // what Read gives once left is empty
	over atomic.Bool // the whole answer came: the gate needs no stop
	once sync.Once
}

// stay tells the gate that somebody still listens.
func (p *pieces) stay() {
	t := time.NewTicker(alive)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			_ = p.nc.Publish(inPrefix+p.id, []byte("alive"))
		case <-p.ctx.Done():
			return
		}
	}
}

// next takes the next piece, whatever it carries.
func (p *pieces) next() (*nats.Msg, error) {
	ctx, stop := context.WithTimeout(p.ctx, p.patience())
	defer stop()
	m, err := p.sub.NextMsgWithContext(ctx)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return nil, log.Code("no_gate").Errorf("the monitoring gate is not running")
	case err != nil && p.ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		return nil, log.Code("no_gate").Errorf("the monitoring gate stopped answering")
	case err != nil:
		return nil, err
	}
	if m.Header.Get(hSeq) != strconv.Itoa(p.seq) {
		return nil, errors.New("a piece of the monitoring gate's answer was lost")
	}
	p.seq++
	p.left = m.Data
	switch m.Header.Get(hEnd) {
	case "":
	case "ok":
		p.end = io.EOF
		p.over.Store(true)
	default:
		p.end = io.ErrUnexpectedEOF
	}
	return m, nil
}

// patience is how long the next piece may take: the first waits for the
// database, whose queries may run for a while; then the gate is heard from
// every so often.
func (p *pieces) patience() time.Duration {
	if p.seq == 0 {
		return 2 * time.Minute
	}
	return 3 * alive
}

func (p *pieces) Read(b []byte) (int, error) {
	for len(p.left) == 0 {
		if p.end != nil {
			return 0, p.end
		}
		if _, err := p.next(); err != nil {
			p.end = err
			return 0, err
		}
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}

func (p *pieces) Close() error {
	p.once.Do(func() {
		p.stop()
		_ = p.sub.Unsubscribe()
		if !p.over.Load() {
			_ = p.nc.Publish(inPrefix+p.id, []byte("stop"))
		}
	})
	return nil
}
