// Package watch is how a host says that Axiom is down (forge 72d-2,
// documentation/Monitoring.md): it looks at what the host should have
// running, keeps what it knows on its own disk and mails by itself, so it
// needs neither NATS, PostgreSQL nor the server, which are what may be
// broken.
package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/collect"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ship"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var log = logging.In("axiomd").Tags("watch")

var checkUp = metrics.Read("axiom_check_up", "1 while a check of the host's own watcher passes.", "type")

// Contact is a person who is mailed (a monContact record).
type Contact struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	// Enabled is whether outages are mailed to them.
	Enabled bool `json:"enabled"`
	// TestAsked is when a test mail to them was last asked for.
	TestAsked string `json:"testAsked,omitempty"`
}

// Test is how a contact's last test mail went.
type Test struct {
	Asked  string    `json:"asked"`
	SentAt time.Time `json:"sentAt,omitzero"`
	Error  string    `json:"error,omitempty"`
}

// failing is a check that does not pass now.
type failing struct {
	Since time.Time `json:"since"`
	Error string    `json:"error"`
	// Told is whether it was mailed; Good since when it passes again.
	Told bool      `json:"told,omitempty"`
	Good time.Time `json:"good,omitzero"`
}

// letter is a message on its way to one person.
type letter struct {
	Contact string    `json:"contact"`
	Subject string    `json:"subject"`
	Body    string    `json:"body"`
	At      time.Time `json:"at"`
}

// state is what the watcher knows, kept in its State folder.
type state struct {
	Contacts []Contact           `json:"contacts"`
	Failing  map[string]*failing `json:"failing"`
	Tests    map[string]Test     `json:"tests"`
	// Sent are the last hour's messages, Held how many were not sent
	// because of them.
	Sent    []time.Time `json:"sent"`
	Held    int         `json:"held"`
	Letters []letter    `json:"letters"`
	Problem string      `json:"problem"`
}

// Watcher looks and tells.
type Watcher struct {
	Config Config
	// File is where its state is kept ("" keeps none).
	File string
	// Every is how often it looks (30 s), After how long something fails
	// before it is told and passes before it is back (2 min), PerHour the
	// most messages (6), Limit how long a check may take (15 s).
	Every, After, Limit time.Duration
	PerHour             int

	// Running says whether a container runs. Exec, Space, Send and Now are
	// set by tests.
	Running func(ctx context.Context, container string) (bool, error)
	Exec    func(ctx context.Context, name string, args ...string) (string, error)
	Space   func(path string) (total, free uint64, err error)
	Send    func(ctx context.Context, to, subject, body string, at time.Time) error
	Now     func() time.Time
	// Up is how long the machine has been running.
	Up func() time.Duration

	once sync.Once
	mu   sync.Mutex
	s    state
	kick chan struct{}
}

var redact = ship.Redact

func (w *Watcher) init() {
	w.once.Do(func() {
		def := func(d *time.Duration, v time.Duration) {
			if *d == 0 {
				*d = v
			}
		}
		def(&w.Every, 30*time.Second)
		def(&w.After, 2*time.Minute)
		def(&w.Limit, 15*time.Second)
		if w.PerHour == 0 {
			w.PerHour = 6
		}
		if w.Exec == nil {
			w.Exec = run
		}
		if w.Space == nil {
			w.Space = collect.Space
		}
		if w.Now == nil {
			w.Now = time.Now
		}
		if w.Up == nil {
			w.Up = uptime
		}
		if w.Send == nil {
			w.Send = func(ctx context.Context, to, subject, body string, at time.Time) error {
				m, err := readMail(w.Config.MailFile)
				if err != nil {
					return err
				}
				return m.Send(ctx, to, subject, body, at)
			}
		}
		w.kick = make(chan struct{}, 1)
		if w.File != "" {
			if raw, err := os.ReadFile(w.File); err == nil {
				_ = json.Unmarshal(raw, &w.s)
			}
		}
		for id, f := range w.s.Failing {
			if !f.Told {
				delete(w.s.Failing, id) // nobody looked meanwhile
			}
		}
		if w.s.Failing == nil {
			w.s.Failing = map[string]*failing{}
		}
		if w.s.Tests == nil {
			w.s.Tests = map[string]Test{}
		}
	})
}

// SetContacts takes who is told, as desired state has them now, and sends
// the test mails asked for since. With nobody enabled the last ones who
// were stay told: an outage is never told to no one.
func (w *Watcher) SetContacts(cs []Contact) {
	w.init()
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.ContainsFunc(cs, func(c Contact) bool { return c.Enabled }) {
		for _, old := range w.s.Contacts {
			i := slices.IndexFunc(cs, func(c Contact) bool { return c.ID == old.ID })
			if !old.Enabled {
				continue
			}
			if i < 0 {
				cs = append(cs, old)
			} else {
				cs[i].Enabled = true
			}
		}
	}
	if slices.Equal(cs, w.s.Contacts) {
		return
	}
	w.s.Contacts = cs
	w.keep()
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Report is what the host's facts say of its watcher.
func (w *Watcher) Report() map[string]any {
	w.init()
	w.mu.Lock()
	defer w.mu.Unlock()
	down := []map[string]any{}
	for _, k := range w.Config.Checks {
		if f := w.s.Failing[k.ID]; f != nil && w.old(f) {
			down = append(down, map[string]any{"id": k.ID, "title": k.Title, "since": f.Since.UTC().Format(time.RFC3339), "error": f.Error})
		}
	}
	tests := map[string]Test{}
	for id, t := range w.s.Tests {
		tests[id] = t
	}
	return map[string]any{"checks": len(w.Config.Checks), "failing": down, "tests": tests, "waiting": len(w.s.Letters), "problem": w.s.Problem}
}

// Collect adds what the checks found to a batch of figures.
func (w *Watcher) Collect(b *metrics.Batch) {
	w.init()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, k := range w.Config.Checks {
		b.Bool(checkUp, w.s.Failing[k.ID] == nil, k.ID)
	}
}

// Run looks until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	w.init()
	t := time.NewTicker(w.Every)
	defer t.Stop()
	for {
		w.Look(ctx)
		w.tests(ctx)
		w.post(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.kick:
		}
	}
}

// starting is how long a machine gets to start everything after a boot.
const starting = 6 * time.Minute

// uptime is how long Linux has been running, long when it cannot be read.
func uptime() time.Duration {
	raw, err := os.ReadFile("/proc/uptime")
	if err == nil {
		s, _, _ := strings.Cut(string(raw), " ")
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return time.Duration(v * float64(time.Second))
		}
	}
	return 24 * time.Hour
}

// quiet is until when what fails is meant to: while something is restarted
// on purpose, and after a boot. Never more than an hour from now, so a file
// left behind does not silence the watcher.
func (w *Watcher) quiet() time.Time {
	if up := w.Up(); up < starting {
		return w.Now().Add(starting - up)
	}
	raw, err := os.ReadFile(w.Config.QuietFile)
	if err != nil {
		return time.Time{}
	}
	s, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	at := time.Unix(s, 0)
	if err != nil || at.Sub(w.Now()) > time.Hour {
		return time.Time{}
	}
	return at
}

// old is whether something has failed long enough to be told.
func (w *Watcher) old(f *failing) bool { return f.Told || w.Now().Sub(f.Since) >= w.After }

// Look does every check once and writes the messages that are due.
func (w *Watcher) Look(ctx context.Context) {
	w.init()
	errs := make([]error, len(w.Config.Checks))
	w.mu.Lock()
	told := make([]bool, len(errs))
	for i, k := range w.Config.Checks {
		told[i] = w.s.Failing[k.ID] != nil && w.s.Failing[k.ID].Told
	}
	w.mu.Unlock()
	var wg sync.WaitGroup
	for i, k := range w.Config.Checks {
		wg.Go(func() {
			cctx, cancel := context.WithTimeout(ctx, w.Limit)
			defer cancel()
			errs[i] = w.look(cctx, k, told[i])
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return // stopping, which fails every check
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.Now()
	quiet := w.quiet().After(now)
	known := map[string]bool{}
	for i, k := range w.Config.Checks {
		known[k.ID] = true
		f := w.s.Failing[k.ID]
		switch {
		case errs[i] != nil && f == nil:
			w.s.Failing[k.ID] = &failing{Since: now, Error: errs[i].Error()}
		case errs[i] != nil:
			f.Error, f.Good = errs[i].Error(), time.Time{}
			if quiet && !f.Told {
				f.Since = now // counted from the end of the quiet time
			}
		case f != nil && !f.Told:
			delete(w.s.Failing, k.ID)
		case f != nil && f.Good.IsZero():
			f.Good = now
		}
	}
	for id := range w.s.Failing {
		if !known[id] {
			delete(w.s.Failing, id) // no longer looked at
		}
	}
	if !quiet {
		w.tell(ctx, now)
	}
	w.keep()
}

// tell writes a message when something new has failed for long enough, and
// one when all that was told has passed for as long.
func (w *Watcher) tell(ctx context.Context, now time.Time) {
	var due, all, told, back []Check
	for _, k := range w.Config.Checks {
		f := w.s.Failing[k.ID]
		if f == nil {
			continue
		}
		if f.Told {
			told = append(told, k)
			if !f.Good.IsZero() && now.Sub(f.Good) >= w.After {
				back = append(back, k)
			}
		} else if now.Sub(f.Since) >= w.After {
			due = append(due, k)
		}
		if f.Good.IsZero() {
			all = append(all, k)
		}
	}
	switch {
	case len(due) > 0:
		if !w.may(now) {
			return // told once the hour allows it
		}
		w.write(now, "Down: "+titles(all), w.down(ctx, all, now))
		for _, k := range all {
			w.s.Failing[k.ID].Told = true
		}
	case len(told) > 0 && len(back) == len(told):
		if !w.may(now) {
			return
		}
		var b strings.Builder
		for _, k := range told {
			f := w.s.Failing[k.ID]
			fmt.Fprintf(&b, "%s works again. It was down from %s to %s, %s.\n", k.Title, clock(f.Since), clock(f.Good), span(f.Good.Sub(f.Since)))
			delete(w.s.Failing, k.ID)
		}
		w.write(now, "Working again: "+titles(told), b.String()+w.foot())
	}
}

// may counts a message against the hour's.
func (w *Watcher) may(now time.Time) bool {
	w.s.Sent = slices.DeleteFunc(w.s.Sent, func(t time.Time) bool { return now.Sub(t) >= time.Hour })
	if len(w.s.Sent) >= w.PerHour {
		w.s.Held++
		return false
	}
	w.s.Sent = append(w.s.Sent, now)
	return true
}

func (w *Watcher) down(ctx context.Context, all []Check, now time.Time) string {
	var b strings.Builder
	if w.s.Held > 0 {
		fmt.Fprintf(&b, "At most %d messages are sent in an hour, so this one waited.\n\n", w.PerHour)
		w.s.Held = 0
	}
	// The journals are read together: a machine in trouble answers slowly
	logs := make([]string, len(all))
	var wg sync.WaitGroup
	for i, k := range all {
		wg.Go(func() { logs[i] = w.lines(ctx, k.Logs) })
	}
	wg.Wait()
	for i, k := range all {
		f := w.s.Failing[k.ID]
		fmt.Fprintf(&b, "%s\n  %s\n  Since %s, %s ago.\n", k.Title, redact(f.Error), clock(f.Since), span(now.Sub(f.Since)))
		if k.Help != "" {
			fmt.Fprintf(&b, "  What usually helps, on the host: %s\n", k.Help)
		}
		if logs[i] != "" {
			fmt.Fprintf(&b, "\n  Its last lines:\n    %s\n", strings.ReplaceAll(logs[i], "\n", "\n    "))
		}
		b.WriteString("\n")
	}
	return b.String() + "Another message follows when it works again." + w.foot()
}

func (w *Watcher) foot() string {
	host, _ := os.Hostname()
	return "\n\nSent by the host " + host + " itself. Who is told: Infrastructure › Alerts."
}

func (w *Watcher) write(now time.Time, subject, body string) {
	for _, c := range w.s.Contacts {
		if c.Enabled {
			w.s.Letters = append(w.s.Letters, letter{Contact: c.ID, Subject: "[" + w.Config.Name + "] " + subject, Body: body, At: now})
		}
	}
	log.With("failing", len(w.s.Failing)).Warn(context.Background(), "axiomd: %s", subject)
}

// post sends what waits. What cannot be sent is tried again at every look
// for a day, to the address its contact has by then.
func (w *Watcher) post(ctx context.Context) {
	w.mu.Lock()
	waiting, contacts := w.s.Letters, w.s.Contacts
	w.mu.Unlock()
	if len(waiting) == 0 {
		return
	}
	errs := make([]error, len(waiting))
	gone := make([]bool, len(waiting))
	var wg sync.WaitGroup
	for i, l := range waiting {
		j := slices.IndexFunc(contacts, func(c Contact) bool { return c.ID == l.Contact })
		if j < 0 || w.Now().Sub(l.At) > 24*time.Hour {
			gone[i] = true
			continue
		}
		wg.Go(func() { errs[i] = w.send(ctx, contacts[j], l.Subject, l.Body, l.At) })
	}
	wg.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	var left []letter
	problem := ""
	for i, l := range waiting {
		if errs[i] != nil && !gone[i] {
			left = append(left, l)
			problem = errs[i].Error()
		}
	}
	if problem != "" && problem != w.s.Problem {
		log.With("waiting", len(left)).Warn(ctx, "axiomd: an outage cannot be mailed: %s", problem)
	}
	w.s.Letters, w.s.Problem = append(left, w.s.Letters[len(waiting):]...), problem
	w.keep()
}

func (w *Watcher) send(ctx context.Context, c Contact, subject, body string, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 2*w.Limit)
	defer cancel()
	return w.Send(ctx, c.Email, subject, body, at)
}

// tests sends each test mail asked for once.
func (w *Watcher) tests(ctx context.Context) {
	w.mu.Lock()
	var ask []Contact
	for _, c := range w.s.Contacts {
		if c.TestAsked != "" && w.s.Tests[c.ID].Asked != c.TestAsked {
			ask = append(ask, c)
		}
	}
	w.mu.Unlock()
	for _, c := range ask {
		now := w.Now()
		t := Test{Asked: c.TestAsked}
		err := w.send(ctx, c, "["+w.Config.Name+"] Test", "This is how you will be told when "+w.Config.Name+" is down. Nothing is wrong now."+w.foot(), now)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			t.Error = err.Error()
		} else {
			t.SentAt = now.UTC()
		}
		w.mu.Lock()
		w.s.Tests[c.ID] = t
		w.keep()
		w.mu.Unlock()
	}
}

// keep writes the state down; it holds addresses and no password.
func (w *Watcher) keep() {
	if w.File == "" {
		return
	}
	raw, _ := json.Marshal(w.s)
	_ = os.MkdirAll(filepath.Dir(w.File), 0o700)
	err := os.WriteFile(w.File+".new", raw, 0o600)
	if err == nil {
		err = os.Rename(w.File+".new", w.File)
	}
	if err != nil {
		log.Debug(context.Background(), "axiomd: the watcher's state is not kept: %v", err)
	}
}

func titles(cs []Check) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Title)
	}
	if len(out) > 3 {
		out = append(out[:3], fmt.Sprintf("%d more", len(cs)-3))
	}
	return strings.Join(out, ", ")
}

func clock(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func span(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m == 1:
		return "1 minute"
	case m < 120:
		return fmt.Sprintf("%d minutes", m)
	}
	return fmt.Sprintf("%d hours", m/60)
}
