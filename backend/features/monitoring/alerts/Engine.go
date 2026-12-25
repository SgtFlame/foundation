package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	// Every is how often the rules are looked at.
	Every = 30 * time.Second
	// Keep is how long a closed alert is kept.
	Keep = 90 * 24 * time.Hour

	leaseKey = "monitoring-alerts"
	atOnce   = 4 // rules read at a time
	unread   = 3 // looks a rule may fail before that is an alert itself
)

// Message is a mail to one person. ID is the same when it is sent again,
// so that a mail server is given it once.
type Message struct{ ID, To, Subject, Body string }

// Deps are what watching needs.
type Deps struct {
	Records data.Deps
	// Figures and Logs read the stores; Logs may name nothing.
	Figures *figures.Store
	Logs    func() *figures.Store
	// Names name machines and tenants.
	Names func(ctx context.Context) figures.Names
	// Control is the control account's JetStream, for the lease.
	Control jetstream.JetStream
	Process string
	// Held is true while a restored server's work waits.
	Held func() bool
	// Pause says why nobody is told now, such as a planned pause; "" when
	// they are.
	Pause func(ctx context.Context, now time.Time) string
	// Recipients are the users notified.
	Recipients func(ctx context.Context) []string
	// Mail sends one mail (nil: none is sent).
	Mail func(ctx context.Context, m Message) error
	// Address is where the deployment is reached, for links in mails.
	Address string
	// Explain has urgent alerts explained by themselves (nil: none are).
	Explain *Explainer
}

// Engine looks at the rules, tells people and keeps the alerts.
type Engine struct {
	Deps  Deps
	fails map[string]int // looks in a row a rule could not be read
	swept time.Time
}

// Start keeps the built-in rules and watches until ctx ends. One process
// at a time holds the lease and looks; that another took over in between
// shows in nothing, since all that is remembered is in the alerts and the
// stores.
func Start(ctx context.Context, d Deps) {
	lease := ctl.NewLease(d.Control, leaseKey, d.Process)
	go lease.Run(ctx)
	go func() {
		e := &Engine{Deps: d}
		seeded, failing := false, false
		for {
			now := time.Now()
			if d.Held == nil || !d.Held() {
				var err error
				if !seeded {
					var rules []Builtin
					if rules, err = Builtins(); err == nil {
						err = Seed(ctx, d.Records, rules)
					}
					seeded = err == nil
				}
				if err == nil && lease.Held() {
					err = e.Look(ctx, now)
				}
				if err != nil && ctx.Err() == nil && !failing {
					log.Warn(ctx, "the alerts cannot be looked at: %v", err)
				}
				failing = err != nil
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(max(time.Second, time.Until(now.Truncate(Every).Add(Every+2*time.Second)))):
			}
		}
	}()
}

// alert is a monAlert.
type alert struct {
	ID          string            `json:"_id"`
	Title       string            `json:"title"`
	Rule        string            `json:"rule"`
	Subject     string            `json:"subject"`
	SubjectKey  string            `json:"subjectKey"`
	Labels      map[string]string `json:"labels"`
	Number      int               `json:"number"`
	State       string            `json:"state"`
	Severity    string            `json:"severity"`
	ValueText   string            `json:"valueText"`
	Detail      string            `json:"detail"`
	Since       time.Time         `json:"since"`
	OpenedAt    time.Time         `json:"openedAt"`
	ClosedAt    *time.Time        `json:"closedAt"`
	Ending      string            `json:"ending"`
	HeldBack    string            `json:"heldBack"`
	ToldAt      *time.Time        `json:"toldAt"`
	BackupAt    *time.Time        `json:"backupAt"`
	Reminders   int               `json:"reminders"`
	RemindedAt  *time.Time        `json:"remindedAt"`
	EndToldAt   *time.Time        `json:"endToldAt"`
	MailProblem string            `json:"mailProblem"`

	ExplainAskedAt *time.Time `json:"explainAskedAt"`
}

// thing is one of what a rule watches, with its figures.
type thing struct {
	labels map[string]string
	points []figures.Point
}

// key tells one thing from another.
func (t thing) key() string {
	names := make([]string, 0, len(t.labels))
	for k := range t.labels {
		if k != "__name__" {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, k := range names {
		fmt.Fprintf(&b, "%s=%s;", k, t.labels[k])
	}
	return b.String()
}

// words name a thing for a person.
func words(labels map[string]string, names figures.Names) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if k != "__name__" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	out := []string{}
	for _, k := range keys {
		if w := names.Of(k, labels[k]); w != "" && !slices.Contains(out, w) { // the vault service of the vault container is vault
			out = append(out, w)
		}
	}
	return strings.Join(out, ", ")
}

// Look goes through every rule once: opens and closes alerts, then tells
// people what they have not been told.
func (e *Engine) Look(ctx context.Context, now time.Time) error {
	d := e.Deps.Records
	if e.fails == nil {
		e.fails = map[string]int{}
	}
	if err := d.Projections.Settle(ctx, features.RootTenantID, "records.record"); err != nil {
		return log.Wrap(err)
	}
	rules, err := read[Rule](ctx, d, data.Query{Entity: EntityRule})
	if err != nil {
		return err
	}
	open, err := read[alert](ctx, d, data.Query{Entity: EntityAlert, Filter: &data.Filter{Field: "state", Op: "in", Value: json.RawMessage(`["open","seen"]`)}})
	if err != nil {
		return err
	}
	names := figures.Names{}
	if e.Deps.Names != nil {
		names = e.Deps.Names(ctx)
	}
	to := now.Truncate(Every)

	// What cannot be read: one alert for a store that is away, one for each
	// rule its store refuses
	var own *Rule
	away := map[string]bool{}
	missed := []thing{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	turns := make(chan struct{}, atOnce)
	var errs []error
	on := map[string]bool{}
	for _, r := range rules {
		if r.Kind == "own" && r.Builtin == "unread" {
			own = &r
		}
		if !r.Enabled {
			continue
		}
		on[r.ID] = true
		if r.Kind == "own" {
			continue
		}
		mine := []alert{}
		for _, a := range open {
			if a.Rule == r.ID {
				mine = append(mine, a)
			}
		}
		wg.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			from, got, err := e.figures(ctx, r, to)
			problem := ""
			var wrong *figures.Problem
			if errors.As(err, &wrong) {
				problem = wrong.Message
			}
			mu.Lock()
			if err == nil {
				delete(e.fails, r.ID)
			} else if e.fails[r.ID]++; e.fails[r.ID] >= unread {
				if problem != "" {
					missed = append(missed, thing{labels: map[string]string{"rule": r.Title}})
				} else if !away[r.Kind] {
					away[r.Kind] = true
					missed = append(missed, thing{labels: map[string]string{"store": map[string]string{"metric": "The store of figures", "log": "The store of logs"}[r.Kind]}})
				}
			}
			mu.Unlock()
			if problem != r.Problem && (err == nil || problem != "") {
				err = errors.Join(err, update(ctx, d, EntityRule, r.ID, "mon-problem-"+r.ID+"-"+text(int(to.Unix())), map[string]any{"problem": problem}))
			}
			if err == nil {
				err = e.judge(ctx, r, mine, got, from, to, names)
			} else if wrong != nil || errors.Is(err, figures.ErrAway) {
				err = nil // told of by the alert of its own
			}
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for id := range e.fails {
		if !on[id] {
			delete(e.fails, id)
		}
	}
	if own != nil && own.Enabled {
		mine := []alert{}
		for _, a := range open {
			if a.Rule == own.ID {
				mine = append(mine, a)
			}
		}
		for i := range missed {
			missed[i].points = []figures.Point{{float64(to.Unix()), 1}}
		}
		one := *own
		one.When, one.Limit, one.Hold, one.Close = "above", 0, 0, 0
		// One failure does not close what three opened
		if len(missed) > 0 || len(e.fails) == 0 {
			errs = append(errs, e.judge(ctx, one, mine, missed, to, to, names))
		}
	}
	for _, a := range open {
		if !on[a.Rule] { // turned off or removed
			errs = append(errs, e.end(ctx, a, to, "off"))
		}
	}
	errs = append(errs, e.tell(ctx, rules, now), e.explain(ctx, now), e.sweep(ctx, now))
	return errors.Join(errs...)
}

// figures reads what a rule watches: from when, and each thing's figures.
// A log rule looks back by itself, so its answer is as of now.
func (e *Engine) figures(ctx context.Context, r Rule, to time.Time) (time.Time, []thing, error) {
	var got []figures.Series
	var err error
	from := to
	if r.Kind == "log" {
		var logs *figures.Store
		if e.Deps.Logs != nil {
			logs = e.Deps.Logs()
		}
		if !logs.Configured() {
			return to, nil, nil // none are kept here
		}
		got, err = logs.Logs(ctx, r.Expr, to)
	} else {
		if !e.Deps.Figures.Configured() {
			return to, nil, nil
		}
		from = to.Add(-max(r.hold(), r.close()) - Every)
		got, err = e.Deps.Figures.Range(ctx, figures.Fill(r.Expr, figures.Window{From: from, To: to, Step: Every}, nil), from, to, Every)
	}
	out := make([]thing, len(got))
	for i, s := range got {
		out[i] = thing{labels: s.Labels, points: s.Points}
	}
	return from, out, err
}

// judge opens, raises and closes one rule's alerts.
func (e *Engine) judge(ctx context.Context, r Rule, open []alert, things []thing, from, to time.Time, names figures.Names) error {
	if r.Kind == "log" {
		r.Hold, r.Close = 0, 0
	}
	var errs []error
	seen := map[string]bool{}
	for _, t := range things {
		key := t.key()
		if seen[key] {
			continue
		}
		seen[key] = true
		i := slices.IndexFunc(open, func(a alert) bool { return a.SubjectKey == key })
		was := i >= 0
		spells := r.play(t.points, was, from, to, Every)
		var last spell
		if len(spells) > 0 {
			last = spells[len(spells)-1]
		}
		v := t.points[len(t.points)-1][1]
		switch {
		case !was && !last.opened.IsZero() && last.closed.IsZero():
			errs = append(errs, e.open(ctx, r, t, key, last, v, to, names))
		case was && len(spells) == 1 && !last.closed.IsZero():
			errs = append(errs, e.end(ctx, open[i], to, "well"))
		case was && open[i].Severity == soon && r.breaks(v, r.Limit) && r.severity(v) == urgent:
			// Told again, as of something new
			errs = append(errs, update(ctx, e.Deps.Records, EntityAlert, open[i].ID, "mon-raise-"+open[i].ID, map[string]any{
				"severity": urgent, "state": "open", "value": v, "valueText": figures.Say(v, r.Unit), "toldAt": nil}))
		}
	}
	for _, a := range open {
		if !seen[a.SubjectKey] { // no figure in the whole time it may take to close
			errs = append(errs, e.end(ctx, a, to, map[bool]string{true: "well", false: "noFigures"}[r.Kind != "metric"]))
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) open(ctx context.Context, r Rule, t thing, key string, s spell, v float64, now time.Time, names figures.Names) error {
	d := e.Deps.Records
	ruleRaw, _ := json.Marshal(r.ID)
	keyRaw, _ := json.Marshal(key)
	before, err := read[alert](ctx, d, data.Query{Entity: EntityAlert, Where: map[string]json.RawMessage{"rule": ruleRaw, "subjectKey": keyRaw}, Sort: []data.Sort{{Field: "number", Desc: true}}, Limit: 1})
	if err != nil {
		return err
	}
	number := 1
	if len(before) > 0 {
		if before[0].State != "closed" {
			return nil // another process opened it since this one read what is open
		}
		number = before[0].Number + 1
	}
	// Two processes looking at once give it the same id, so it opens once
	id := r.ID + "_" + ctl.ScriptKey(ctl.HashOf([]byte(key)))[7:15] + "_" + text(number)
	subject := words(t.labels, names)
	log.Info(ctx, "alert: %s: %s", r.Title, subject)
	values := map[string]any{
		"title": r.Title, "rule": r.ID, "subject": subject, "subjectKey": key, "labels": t.labels, "number": number, "state": "open",
		"severity": r.severity(v), "value": v, "valueText": figures.Say(v, r.Unit), "since": s.since.UTC(), "openedAt": now.UTC()}
	if detail := e.detail(ctx, r, t.labels, now); detail != "" {
		values["detail"] = detail
	}
	return create(ctx, d, EntityAlert, id, "mon-open-"+id, values)
}

func (e *Engine) end(ctx context.Context, a alert, now time.Time, how string) error {
	return update(ctx, e.Deps.Records, EntityAlert, a.ID, "mon-close-"+a.ID, map[string]any{"state": "closed", "closedAt": now.UTC(), "ending": how, "heldBack": ""})
}

// sweep removes what is too old to matter, once an hour.
func (e *Engine) sweep(ctx context.Context, now time.Time) error {
	if now.Sub(e.swept) < time.Hour {
		return nil
	}
	e.swept = now
	d := e.Deps.Records
	for entity, f := range map[string]data.Filter{
		EntityAlert: {Field: "closedAt", Op: "lt", Value: stamp(now.Add(-Keep))},
		EntityQuiet: {Field: "until", Op: "lt", Value: stamp(now.Add(-7 * 24 * time.Hour))},
	} {
		old, err := read[struct {
			ID string `json:"_id"`
		}](ctx, d, data.Query{Entity: entity, Filter: &f, Limit: 200})
		if err != nil {
			return err
		}
		for _, o := range old {
			if err := remove(ctx, d, entity, o.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func stamp(t time.Time) json.RawMessage {
	raw, _ := json.Marshal(t.UTC().Format(time.RFC3339))
	return raw
}
