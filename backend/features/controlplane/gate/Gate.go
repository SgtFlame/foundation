// Package gate is the only way into the deployment's log and metric
// databases (forge 72a-1, documentation/Monitoring.md). VictoriaLogs and
// VictoriaMetrics listen on their own machine only; axiomd gate runs
// beside them and is a client of the deployment's NATS, so no machine
// opens a connection to another (Tony, 2026-12-22: containers reach NATS
// and Vault, never each other). Who a request is from is the subject it
// came on, which NATS lets only that caller publish to.
package gate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/nats-io/nats.go"
)

var log = logging.In("controlplane").Tags("gate")

const (
	// MaxBody is the largest body, unpacked; as sent it is one NATS
	// message (natsd.MaxPayload).
	MaxBody = 8 << 20
	// MaxRate is how many bytes a second one machine may send on average,
	// in bursts of up to four bodies.
	MaxRate = 5 << 20
)

// Where the server sends its records, and any client of the databases its
// requests: the databases' own paths.
const (
	PathLogs    = "/insert/jsonline"
	PathMetrics = "/api/v1/import/prometheus"
)

// The subjects, all in the control account.
const (
	serverSubject = "ctl.mon.server" // a request of the server's, as headers and body
	inPrefix      = "ctl.mon.in."    // <id>: the asker still listens, or has stopped
	outPrefix     = "ctl.mon.out."   // <id>: the answer, in pieces
	queue         = "ctl.mon.gate"
)

// Permissions are the gate's own user's.
var Permissions = natsauth.Permissions{
	Pub:       []string{outPrefix + "*"},
	Sub:       []string{ctl.MonitorPutPrefix + ">", serverSubject, inPrefix + "*"},
	Responses: true,
}

// The headers of a request and of the pieces of its answer.
const (
	hMethod   = "Method"
	hURI      = "Uri"
	hType     = "Content-Type"
	hEncoding = "Content-Encoding"
	hStatus   = "Http-Status" // the first piece; a write's only answer
	hSeq      = "Seq"         // from 0: a lost piece is noticed
	hEnd      = "End"         // the last piece: "ok", or "cut" when the database stopped halfway
)

// alive is how often both ends of a long answer (a live tail) say they
// are there; three missed, and the other end gives up.
var alive = 15 * time.Second

const pieceSize = 256 << 10

var (
	readLogs    = regexp.MustCompile(`^/select/logsql/[a-z_]+$`)
	readMetrics = regexp.MustCompile(`^/api/v1/(query|query_range|series|labels|metadata|label/[A-Za-z0-9_:]+/values|status/tsdb)$`)
	idToken     = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)
)

// Gate answers for the databases on its machine.
type Gate struct {
	// Logs and Metrics are the databases' base URLs; a nil one is not there.
	Logs, Metrics *url.URL
	// Now is the clock (time.Now).
	Now func() time.Time

	client *http.Client
	mu     sync.Mutex
	rates  map[string]*bucket
}

type bucket struct {
	left float64
	at   time.Time
}

func (g *Gate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Serve answers on nc until ctx ends.
func (g *Gate) Serve(ctx context.Context, nc *nats.Conn) error {
	g.client = &http.Client{Transport: &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: 16}}
	// Few at once: a machine's write is held in memory twice
	writes, reads := make(chan struct{}, 4), make(chan struct{}, 32)
	put, err := nc.QueueSubscribe(ctl.MonitorPutPrefix+">", queue, func(m *nats.Msg) {
		writes <- struct{}{}
		go func() {
			defer func() { <-writes }()
			status, text := g.put(ctx, m)
			answer := nats.NewMsg(m.Reply)
			answer.Header.Set(hStatus, strconv.Itoa(status))
			answer.Data = []byte(text)
			_ = m.RespondMsg(answer)
		}()
	})
	if err != nil {
		return log.Wrap(err)
	}
	defer put.Unsubscribe()
	ask, err := nc.QueueSubscribe(serverSubject, queue, func(m *nats.Msg) {
		id, ok := strings.CutPrefix(m.Reply, outPrefix)
		if !ok || !idToken.MatchString(id) {
			return
		}
		reads <- struct{}{}
		go func() {
			defer func() { <-reads }()
			g.answer(ctx, nc, id, m)
		}()
	})
	if err != nil {
		return log.Wrap(err)
	}
	defer ask.Unsubscribe()
	<-ctx.Done()
	return nil
}

// put stores what a daemon sent, as its own machine's.
func (g *Gate) put(ctx context.Context, m *nats.Msg) (int, string) {
	t, what, ok := ctl.MonitorPutOf(m.Subject)
	if !ok {
		return http.StatusNotFound, "no such address"
	}
	if !g.allow(t.Key(), len(m.Data)) {
		return http.StatusTooManyRequests, "too much at once"
	}
	body, err := unpack(m.Header.Get(hEncoding), m.Data)
	if err != nil {
		return http.StatusRequestEntityTooLarge, err.Error()
	}
	path, q := PathMetrics, url.Values{"extra_label": {"machine=" + t.ID}}
	if what == ctl.MonitorLogs {
		path, q = PathLogs, logFields(",machine")
		body = Own(body, t)
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	resp, err := g.ask(ctx, http.MethodPost, path, q.Encode(), "", body)
	if err != nil {
		return http.StatusBadGateway, "the database does not answer"
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return resp.StatusCode, string(text)
}

func logFields(more string) url.Values {
	return url.Values{"_stream_fields": {logging.StreamFields + more}, "_msg_field": {"_msg"}, "_time_field": {"_time"}}
}

// ask sends one request to the database path belongs to.
func (g *Gate) ask(ctx context.Context, method, path, query, contentType string, body []byte) (*http.Response, error) {
	db := g.Logs
	if path == PathMetrics || readMetrics.MatchString(path) {
		db = g.Metrics
	}
	if db == nil {
		return nil, errors.New("this gate has no such database")
	}
	u := *db
	u.Path, u.RawQuery = path, query
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if path == PathLogs {
		contentType = "application/stream+json"
	}
	if contentType != "" {
		req.Header.Set(hType, contentType)
	}
	return g.client.Do(req)
}

// answer runs a request of the server's, which may read and may store
// records of its own naming, and sends the answer as it comes.
func (g *Gate) answer(ctx context.Context, nc *nats.Conn, id string, m *nats.Msg) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	heard := make(chan bool, 1)
	in, err := nc.Subscribe(inPrefix+id, func(m *nats.Msg) {
		select {
		case heard <- string(m.Data) != "stop":
		case <-ctx.Done():
		}
	})
	if err != nil {
		return
	}
	defer in.Unsubscribe()
	go func() {
		for {
			select {
			case more := <-heard:
				if !more {
					stop()
					return
				}
			case <-time.After(3 * alive):
				stop()
				return
			case <-ctx.Done():
				return
			}
		}
	}()

	var mu sync.Mutex
	seq := 0
	send := func(head nats.Header, data []byte) {
		mu.Lock()
		defer mu.Unlock()
		if head == nil {
			head = nats.Header{}
		}
		head.Set(hSeq, strconv.Itoa(seq))
		seq++
		_ = nc.PublishMsg(&nats.Msg{Subject: outPrefix + id, Header: head, Data: data})
	}
	whole := func(status int, text string) {
		send(nats.Header{hStatus: {strconv.Itoa(status)}, hType: {"text/plain"}, hEnd: {"ok"}}, []byte(text))
	}

	method := m.Header.Get(hMethod)
	u, err := url.ParseRequestURI(m.Header.Get(hURI))
	if err != nil {
		whole(http.StatusBadRequest, "no address")
		return
	}
	write := method == http.MethodPost && (u.Path == PathLogs || u.Path == PathMetrics)
	read := (method == http.MethodGet || method == http.MethodPost) && (readLogs.MatchString(u.Path) || readMetrics.MatchString(u.Path))
	if !write && !read {
		whole(http.StatusNotFound, "no such address")
		return
	}
	body, err := unpack(m.Header.Get(hEncoding), m.Data)
	if err != nil {
		whole(http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	query := u.RawQuery
	if u.Path == PathLogs {
		query = logFields("").Encode()
	}
	go func() { // a tail may say nothing for long
		t := time.NewTicker(alive)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				mu.Lock()
				begun := seq > 0
				mu.Unlock()
				if begun {
					send(nil, nil)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	resp, err := g.ask(ctx, method, u.Path, query, m.Header.Get(hType), body)
	if err != nil {
		whole(http.StatusBadGateway, "the database does not answer")
		return
	}
	defer resp.Body.Close()
	send(nats.Header{hStatus: {strconv.Itoa(resp.StatusCode)}, hType: {resp.Header.Get(hType)}}, nil)
	buf := make([]byte, pieceSize)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			send(nil, buf[:n])
		}
		if err != nil {
			end := "ok"
			if !errors.Is(err, io.EOF) {
				end = "cut"
			}
			send(nats.Header{hEnd: {end}}, nil)
			return
		}
	}
}

// allow takes n bytes from the caller's allowance.
func (g *Gate) allow(key string, n int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rates == nil {
		g.rates = map[string]*bucket{}
	}
	now := g.now()
	const most = 4 * MaxBody
	b := g.rates[key]
	if b == nil {
		// Forget the machines that are long gone
		for k, old := range g.rates {
			if now.Sub(old.at) > time.Hour {
				delete(g.rates, k)
			}
		}
		b = &bucket{left: most, at: now}
		g.rates[key] = b
	}
	b.left = min(most, b.left+now.Sub(b.at).Seconds()*MaxRate)
	b.at = now
	if b.left < float64(n) {
		return false
	}
	b.left -= float64(n)
	return true
}

// unpack undoes a body's gzip, within MaxBody.
func unpack(encoding string, body []byte) ([]byte, error) {
	if encoding != "gzip" {
		if len(body) > MaxBody {
			return nil, errors.New("the body is too large")
		}
		return body, nil
	}
	z, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the body is not gzip")
	}
	out, err := io.ReadAll(io.LimitReader(z, MaxBody+1))
	if err != nil || len(out) > MaxBody {
		return nil, errors.New("the unpacked body is too large or was cut off")
	}
	return out, nil
}

// Own makes a daemon's records its machine's whatever they claim: machine
// is the target's id, instance the host name it sent only when that is
// part of the id (axiom of instance_westus2_axiom_axiom_1), source
// machine, and no tenant or user, which only the server may name. Lines
// that are not JSON objects are dropped.
func Own(body []byte, t ctl.Target) []byte {
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), MaxBody+1)
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	for sc.Scan() {
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.UseNumber()
		var rec map[string]any
		if dec.Decode(&rec) != nil || rec == nil {
			continue
		}
		for k := range rec {
			if k == "tenant" || k == "user" || strings.HasPrefix(k, "tenant.") || strings.HasPrefix(k, "user.") {
				delete(rec, k)
			}
		}
		name, _ := rec["instance"].(string)
		rec["machine"], rec["instance"], rec["source"] = t.ID, instanceName(t, name), "machine"
		_ = enc.Encode(rec)
	}
	return out.Bytes()
}

func instanceName(t ctl.Target, claimed string) string {
	plain := func(s string) string { return "_" + strings.ReplaceAll(s, "-", "_") + "_" }
	if claimed != "" && strings.Contains(plain(t.ID), plain(claimed)) {
		return claimed
	}
	return t.ID
}
