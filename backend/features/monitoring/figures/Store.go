// Package figures reads what the deployment measures (forge 72c-1): the live
// queries monitoring.range, monitoring.table and monitoring.health over the
// metrics store, which serve reaches over NATS through its gate, or
// directly in development. Whoever asks for the same figures at the same
// time shares one reading.
package figures

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

var log = logging.In("monitoring")

const (
	// Tick is how often figures are sent by whoever measures, and so how
	// often they are read again.
	Tick = 15 * time.Second
	// MaxSeries and MaxPoints bound one expression's answer.
	MaxSeries = 500
	MaxPoints = 1000

	maxAnswer = 32 << 20
	atOnce    = 8 // requests to the store from this process
)

// Series is one line: its labels, and its points, oldest first. A time
// without a figure has no point.
type Series struct {
	Labels map[string]string
	Points []Point
}

// Point is [Unix seconds, value].
type Point [2]float64

// Last is the newest value, false without any.
func (s Series) Last() (float64, bool) {
	if len(s.Points) == 0 {
		return 0, false
	}
	return s.Points[len(s.Points)-1][1], true
}

// Problem is an expression the store refuses, at Position (its characters
// from 0) when the store says where.
type Problem struct {
	Message  string `json:"message"`
	Position *int   `json:"position,omitempty"`
}

func (p *Problem) Error() string { return p.Message }

// ErrAway is a store that does not answer.
var ErrAway = errors.New("the store of figures does not answer")

// Store reads a VictoriaMetrics.
type Store struct {
	target logging.Target
	client *http.Client
	turns  chan struct{}

	mu    sync.Mutex
	reads map[string]*reading
	Reads int // requests made, for tests
}

type reading struct {
	at   time.Time
	done chan struct{}
	out  []Series
	err  error
}

// NewStore reads from t, which may name nothing (Configured).
func NewStore(t logging.Target) *Store {
	return &Store{target: t, client: &http.Client{Timeout: 30 * time.Second}, turns: make(chan struct{}, atOnce), reads: map[string]*reading{}}
}

// Configured is false where figures are not kept.
func (s *Store) Configured() bool { return s != nil && s.target.Configured() }

// Now reads expr as it is at a time.
func (s *Store) Now(ctx context.Context, expr string, at time.Time) ([]Series, error) {
	return s.read(ctx, "/api/v1/query", url.Values{"query": {expr}, "time": {unix(at)}})
}

// Range reads expr from one time to another, a point every step.
func (s *Store) Range(ctx context.Context, expr string, from, to time.Time, step time.Duration) ([]Series, error) {
	if to.Sub(from)/step >= MaxPoints {
		return nil, &Problem{Message: "that is more than " + strconv.Itoa(MaxPoints) + " points: take a longer step"}
	}
	return s.read(ctx, "/api/v1/query_range", url.Values{"query": {expr}, "start": {unix(from)}, "end": {unix(to)}, "step": {strconv.Itoa(int(step.Seconds())) + "s"}})
}

// Logs asks a VictoriaLogs what a LogsQL query ending in stats gives, each
// group a series of one figure. The query says itself how far it looks back.
func (s *Store) Logs(ctx context.Context, query string, at time.Time) ([]Series, error) {
	return s.read(ctx, "/select/logsql/stats_query", url.Values{"query": {query}, "time": {unix(at)}})
}

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// read asks the store once for everybody who wants the same: the first asks
// for all, on a context of its own, so its leaving takes nothing from the
// others.
func (s *Store) read(ctx context.Context, path string, q url.Values) ([]Series, error) {
	// The store would hold back the last 30 seconds, for figures still on
	// their way; ours are read a tick after they were taken
	q.Set("latency_offset", "1s")
	key := path + "?" + q.Encode()
	s.mu.Lock()
	r := s.reads[key]
	if r == nil {
		for k, old := range s.reads {
			if time.Since(old.at) > 2*Tick {
				delete(s.reads, k)
			}
		}
		r = &reading{at: time.Now(), done: make(chan struct{})}
		s.reads[key] = r
		s.Reads++
		go func() {
			own, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer stop()
			r.out, r.err = s.ask(own, path, q)
			if errors.Is(r.err, ErrAway) { // ask again next time
				s.mu.Lock()
				delete(s.reads, key)
				s.mu.Unlock()
			}
			close(r.done)
		}()
	}
	s.mu.Unlock()
	select {
	case <-r.done:
		return r.out, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Store) ask(ctx context.Context, path string, q url.Values) ([]Series, error) {
	select {
	case s.turns <- struct{}{}:
		defer func() { <-s.turns }()
	case <-ctx.Done():
		return nil, ErrAway
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.target.URL+path, strings.NewReader(q.Encode()))
	if err != nil {
		return nil, log.Wrap(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.target.Do(s.client, req)
	if err != nil {
		log.Debug(ctx, "reading figures: %v", err)
		return nil, ErrAway
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, ErrAway
	}
	if len(raw) > maxAnswer {
		return nil, &Problem{Message: "that is too much at once: ask for fewer series"}
	}
	return parse(resp.StatusCode, raw, q.Get("query"))
}

func parse(status int, raw []byte, expr string) ([]Series, error) {
	var a struct {
		Error string `json:"error"`
		Data  struct {
			Result []struct {
				Metric map[string]string    `json:"metric"`
				Value  []json.RawMessage    `json:"value"`
				Values [][2]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, ErrAway
	}
	if a.Error != "" {
		if status >= 500 && status != http.StatusUnprocessableEntity {
			return nil, ErrAway
		}
		return nil, problemOf(a.Error, expr)
	}
	out := make([]Series, 0, len(a.Data.Result))
	for _, r := range a.Data.Result {
		if len(out) == MaxSeries {
			break
		}
		one := Series{Labels: r.Metric}
		if len(r.Value) == 2 {
			r.Values = append(r.Values, [2]json.RawMessage{r.Value[0], r.Value[1]})
		}
		for _, p := range r.Values {
			var at float64
			var text string
			if json.Unmarshal(p[0], &at) != nil || json.Unmarshal(p[1], &text) != nil {
				continue
			}
			v, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			one.Points = append(one.Points, Point{at, v})
		}
		if len(one.Points) > 0 {
			out = append(out, one)
		}
	}
	return out, nil
}

var unparsed = regexp.MustCompile(`unparsed data(?: left)?: ("(?:[^"\\]|\\.)*")`)

// problemOf is the store's refusal in one line, with where in expr it
// stopped reading.
func problemOf(text, expr string) *Problem {
	p := &Problem{Message: text}
	if m := unparsed.FindStringSubmatch(text); m != nil {
		if rest, err := strconv.Unquote(m[1]); err == nil && strings.HasSuffix(expr, rest) {
			at := len([]rune(expr)) - len([]rune(rest))
			p.Position = &at
		}
	}
	// It begins by repeating the question
	if i := strings.Index(text, "): "); i >= 0 && strings.HasPrefix(text, "error when executing") {
		p.Message = "cannot read the expression: " + text[i+3:]
	}
	if len(p.Message) > 400 {
		p.Message = p.Message[:400] + "…"
	}
	return p
}
