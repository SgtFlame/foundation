package metrics

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

// Steps say where a request's time went (forge 72e-1): each piece of work
// it caused, what it was, when it began and how long it took, as a tree
// under the request's trace. They are noted in memory while the request
// runs and thrown away with it, unless it is worth keeping: slow for its
// kind, failed, a person's with full logging on, or one in a few hundred.
//
// A request is done in parts: what one process did in one go. Work that a
// request causes elsewhere (a service in another process) or later (a
// projection's fold, a job) is a part of its own, which knows the step
// that caused it (From). A part that is not worth keeping by itself is
// held a while, since a later or a waiting one may be: the word to keep a
// trace reaches the parts that are held, here and in every other process
// (Keeper.Tell).
//
// A step's name is one of a few, as a label is: a command, a route, a
// table, never an id, an address, SQL or anything a person wrote.

// Kinds of work that begin a part, each with its own idea of slow.
const (
	KindRequest  = "request"  // an HTTP request
	KindService  = "service"  // a service's operation, called over NATS
	KindCommand  = "command"  // a command, until it is committed
	KindQuery    = "query"    // a live query, until its first answer
	KindCall     = "call"     // a call on the live connection, a chat message among them
	KindPage     = "page"     // a page opened, until its first content
	KindEvent    = "event"    // a click or an entry on a page
	KindFold     = "fold"     // an event folded into a projection
	KindFollower = "follower" // an event handled by a follower
	KindJob      = "job"      // a run of a job
)

// Kinds of work inside a part.
const (
	KindWait      = "wait"
	KindDecide    = "decide"
	KindCommit    = "commit"
	KindDraw      = "draw"
	KindDatabase  = "database"
	KindBlueprint = "blueprint"
	KindNode      = "node"
	KindModel     = "model"
	KindSearch    = "search"
	KindTool      = "tool"
	KindConnector = "connector"
	KindSend      = "service.call"
)

const (
	// MaxSteps is how many steps one part keeps apart.
	MaxSteps = 500
	// short is a step that is told together with the others of its kind.
	short = 10 * time.Millisecond

	holdFor  = time.Minute
	holdMost = 20000 // steps held by a process
	keptFor  = 10 * time.Minute
	keptMost = 1000 // parts of one trace kept by a process
)

// Timed is a step as it is kept.
type Timed struct {
	ID      string
	Parent  string // the step that caused it, in this part or another's
	Kind    string
	Name    string
	Outcome string
	Start   time.Time
	Took    time.Duration
	// Count is how many short steps of one kind, name and parent are told
	// here together: Took is their sum, and Last when the last one ended.
	Count int
	Last  time.Time
}

// Part is what one process did for a request in one go. Its last step is
// the whole of it.
type Part struct {
	Trace, Tenant, User string
	Steps               []Timed
	Left                int // steps beyond MaxSteps, left out
}

// Whole is the step that is all of the part.
func (p Part) Whole() Timed { return p.Steps[len(p.Steps)-1] }

// span is a step that has begun.
type span struct {
	c      *collector
	id     string
	parent *span
	from   string // the parent's id
	kids   bool   // under c.mu, as what follows
	over   bool
	// What was only noted under it, kept until it ends: when it is told
	// together with others, so is what was noted under each.
	notes []Timed
	short map[shortKey]int // index in notes
}

type collector struct {
	keeper *Keeper
	mu     sync.Mutex
	ended  bool
	part   Part
	short  map[shortKey]int // index in part.Steps
}

type shortKey struct{ parent, kind, name, outcome string }

type (
	spanKey struct{}
	fromKey struct{}
)

func current(ctx context.Context) *span {
	s, _ := ctx.Value(spanKey{}).(*span)
	return s
}

var keeper atomic.Pointer[Keeper]

// UseKeeper sets where the process's steps go; nil notes none.
func UseKeeper(k *Keeper) { keeper.Store(k) }

// Timing is a step that is running; a nil one is not noted.
type Timing struct {
	s          *span
	kind, name string
	start      time.Time
	whole      bool
	once       atomic.Bool
}

func newID() string { return fmt.Sprintf("%016x", rand.Uint64()) }

// From gives ctx the trace and step that caused the work it is for, as
// another process or an earlier request handed them on (StepOf). An empty
// trace leaves ctx as it is.
func From(ctx context.Context, trace, step string) context.Context {
	if trace == "" {
		return ctx
	}
	ctx = logging.WithContext(ctx, logging.FromContext(ctx).Trace(trace))
	return context.WithValue(ctx, fromKey{}, step)
}

// StepOf is the step ctx is in, to hand on beside its trace.
func StepOf(ctx context.Context) string {
	if s := current(ctx); s != nil && s.open() {
		return s.id
	}
	return ""
}

func (s *span) open() bool {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return !s.c.ended
}

// Begin notes work of a kind that may begin a part: a step of the request
// ctx is in when that is still running, else a part of its own, under
// ctx's trace or a new one. End it with how it ended.
func Begin(ctx context.Context, kind, name string) (context.Context, *Timing) {
	k := keeper.Load()
	if k == nil {
		return ctx, nil
	}
	if s := current(ctx); s != nil && s.open() {
		return Step(ctx, kind, name)
	}
	trace := logging.TraceFrom(ctx)
	if trace == "" {
		trace = logging.NewTraceID()
		ctx = logging.WithContext(ctx, logging.FromContext(ctx).Trace(trace))
	}
	c := &collector{keeper: k}
	c.part.Trace = trace
	c.part.Tenant, c.part.User = logging.Who(ctx)
	s := &span{c: c, id: newID()}
	if current(ctx) == nil { // else ctx outlived the request it came with
		s.from, _ = ctx.Value(fromKey{}).(string)
	}
	return context.WithValue(ctx, spanKey{}, s), &Timing{s: s, kind: kind, name: name, start: time.Now(), whole: true}
}

// Step notes work inside a request, and nothing outside one.
func Step(ctx context.Context, kind, name string) (context.Context, *Timing) {
	p := current(ctx)
	if p == nil {
		return ctx, nil
	}
	p.c.mu.Lock()
	ended := p.c.ended
	p.kids = true
	p.c.mu.Unlock()
	if ended {
		return ctx, nil
	}
	s := &span{c: p.c, id: newID(), parent: p, from: p.id}
	return context.WithValue(ctx, spanKey{}, s), &Timing{s: s, kind: kind, name: name, start: time.Now()}
}

// Note is Step for work that is over and caused none of its own.
func Note(ctx context.Context, kind, name string, start time.Time, outcome string) {
	p := current(ctx)
	if p == nil {
		return
	}
	took := time.Since(start)
	t := Timed{Kind: kind, Name: name, Outcome: outcome, Start: start, Took: took, Count: 1, Last: start.Add(took)}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	if p.over {
		t.Parent = p.id
		p.c.add(t, true)
		return
	}
	full := len(p.notes) >= MaxSteps
	if full || took < short && kind != KindDraw { // each drawing waits for others
		key := shortKey{"", kind, name, outcome}
		if i, ok := p.short[key]; ok {
			p.notes[i].with(t)
			return
		}
		if !full {
			if p.short == nil {
				p.short = map[shortKey]int{}
			}
			p.short[key] = len(p.notes)
		}
	}
	if full {
		p.c.part.Left++
		return
	}
	p.notes = append(p.notes, t)
}

// with tells another step together with t.
func (t *Timed) with(o Timed) {
	t.Count += o.Count
	t.Took += o.Took
	if o.Start.Before(t.Start) {
		t.Start = o.Start
	}
	if o.Last.After(t.Last) {
		t.Last = o.Last
	}
}

// close ends s as the step it is told as, under c.mu, and tells what was
// noted under it.
func (s *span) close(as string) {
	s.over = true
	for _, n := range s.notes {
		if as == "" {
			s.c.part.Left += n.Count
			continue
		}
		n.Parent = as
		s.c.add(n, true)
	}
	s.notes, s.short = nil, nil
}

// End ends the step; only the first call counts.
func (t *Timing) End(outcome string) {
	if t == nil || t.once.Swap(true) {
		return
	}
	c := t.s.c
	done := Timed{ID: t.s.id, Parent: t.s.from, Kind: t.kind, Name: t.name, Outcome: outcome, Start: t.start, Took: time.Since(t.start), Count: 1}
	done.Last = done.Start.Add(done.Took)
	c.mu.Lock()
	if !t.whole {
		t.s.close(c.add(done, !t.s.kids))
		c.mu.Unlock()
		return
	}
	t.s.close(done.ID)
	c.ended = true
	c.part.Steps = append(c.part.Steps, done)
	part := c.part
	c.mu.Unlock()
	c.keeper.finish(part)
}

// Drop ends a part that is not to be told at all, such as a connection
// that stays open by design.
func (t *Timing) Drop() {
	if t == nil || t.once.Swap(true) || !t.whole {
		return
	}
	t.s.c.mu.Lock()
	t.s.c.ended = true
	t.s.c.mu.Unlock()
}

// add tells a step, under c.mu, and gives the id it is told as: that of
// others like it when it is short and caused no other, none when there is
// no room for it.
func (c *collector) add(t Timed, alone bool) string {
	if c.ended {
		return ""
	}
	full := len(c.part.Steps) >= MaxSteps
	if alone && (full || t.Count > 1 || t.Took < short && t.Kind != KindDraw) {
		key := shortKey{t.Parent, t.Kind, t.Name, t.Outcome}
		if i, ok := c.short[key]; ok {
			c.part.Steps[i].with(t)
			return c.part.Steps[i].ID
		}
		if !full {
			if c.short == nil {
				c.short = map[shortKey]int{}
			}
			c.short[key] = len(c.part.Steps)
		}
	}
	if full {
		c.part.Left += t.Count
		return ""
	}
	if t.ID == "" {
		t.ID = newID()
	}
	c.part.Steps = append(c.part.Steps, t)
	return t.ID
}

// Keeping says which requests are worth keeping.
type Keeping struct {
	// Slow is how long each kind may take; Otherwise that of a kind it
	// does not name.
	Slow      map[string]time.Duration
	Otherwise time.Duration
	// OneIn keeps one request in so many whatever it took; 0 none.
	OneIn uint64
}

// Keeper decides which parts are kept and stores them.
type Keeper struct {
	// Store takes a part to keep. It must not block.
	Store func(Part)
	// Watched tells whether everything a person causes is kept: full
	// logging is on for them.
	Watched func(user string) bool
	// Tell passes the word to keep a trace to the other processes, which
	// give it to Heard.
	Tell func(trace string)

	keeping atomic.Pointer[Keeping]

	mu     sync.Mutex
	held   []heldPart // oldest first
	steps  int        // of held
	traces map[string]int
	kept   map[string]*keptTrace
	swept  time.Time
}

// keptTrace is a trace whose parts are kept as they end, up to keptMost:
// installing an app is thousands of commands and folds under one trace.
type keptTrace struct {
	at    time.Time
	parts int
}

type heldPart struct {
	Part
	at time.Time
}

// Set changes what is worth keeping.
func (k *Keeper) Set(w Keeping) { k.keeping.Store(&w) }

// worth tells whether a part is worth keeping by itself, and whether the
// other parts of its request need telling: those of one that is kept by
// chance know by its trace.
func (k *Keeper) worth(p Part) (keep, tell bool) {
	w := k.keeping.Load()
	if w == nil {
		return false, false
	}
	whole := p.Whole()
	slow, ok := w.Slow[whole.Kind]
	if !ok {
		slow = w.Otherwise
	}
	switch {
	case slow > 0 && whole.Took >= slow, whole.Outcome == "failed", whole.Outcome == "5xx", whole.Outcome == "timeout":
		return true, true
	case p.User != "" && k.Watched != nil && k.Watched(p.User):
		return true, true
	}
	return w.OneIn > 0 && hash(p.Trace)%w.OneIn == 0, false
}

// hash is FNV-1a, the same in every process.
func hash(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}

func (k *Keeper) finish(p Part) {
	keep, tell := k.worth(p)
	now := time.Now()
	k.mu.Lock()
	k.sweep(now)
	if !keep {
		if _, ok := k.kept[p.Trace]; !ok {
			k.hold(p, now)
			k.mu.Unlock()
			return
		}
		tell = false
	}
	parts, first := k.take(p.Trace, now, tell)
	if keep { // it has room whatever else is kept
		parts = append(k.fit(p.Trace, parts), p)
	} else {
		parts = k.fit(p.Trace, append(parts, p))
	}
	k.mu.Unlock()
	for _, o := range parts {
		k.Store(o)
	}
	if tell && first && k.Tell != nil {
		k.Tell(p.Trace)
	}
}

// Heard keeps what this process did for a trace, and does.
func (k *Keeper) Heard(trace string) {
	k.mu.Lock()
	others, _ := k.take(trace, time.Now(), true)
	others = k.fit(trace, others)
	k.mu.Unlock()
	for _, o := range others {
		k.Store(o)
	}
}

// fit gives as many of a trace's parts as there is room for, the last
// first, under mu.
func (k *Keeper) fit(trace string, parts []Part) []Part {
	kept := k.kept[trace]
	if kept == nil { // by chance: its parts are not counted
		return parts
	}
	if room := max(keptMost-kept.parts, 0); len(parts) > room {
		parts = parts[len(parts)-room:]
	}
	kept.parts += len(parts)
	return parts
}

func (k *Keeper) hold(p Part, now time.Time) {
	if k.traces == nil {
		k.traces = map[string]int{}
	}
	k.held = append(k.held, heldPart{p, now})
	k.steps += len(p.Steps)
	k.traces[p.Trace]++
	for k.steps > holdMost {
		k.drop()
	}
}

func (k *Keeper) drop() {
	p := k.held[0]
	k.held[0] = heldPart{}
	k.held = k.held[1:]
	k.steps -= len(p.Steps)
	if k.traces[p.Trace]--; k.traces[p.Trace] <= 0 {
		delete(k.traces, p.Trace)
	}
}

// take gives the held parts of a trace, and remembers it when mark is set;
// first tells that it was not before.
func (k *Keeper) take(trace string, now time.Time, mark bool) (parts []Part, first bool) {
	if mark {
		kept := k.kept[trace]
		if first = kept == nil; first {
			if k.kept == nil {
				k.kept = map[string]*keptTrace{}
			}
			kept = &keptTrace{}
			k.kept[trace] = kept
		}
		kept.at = now
	}
	if k.traces[trace] == 0 {
		return nil, first
	}
	left := k.held[:0]
	for _, h := range k.held {
		if h.Trace == trace {
			parts = append(parts, h.Part)
			k.steps -= len(h.Steps)
			continue
		}
		left = append(left, h)
	}
	clear(k.held[len(left):])
	k.held = left
	delete(k.traces, trace)
	return parts, first
}

func (k *Keeper) sweep(now time.Time) {
	for len(k.held) > 0 && now.Sub(k.held[0].at) > holdFor {
		k.drop()
	}
	if now.Sub(k.swept) < holdFor {
		return
	}
	k.swept = now
	for t, kept := range k.kept {
		if now.Sub(kept.at) > keptFor {
			delete(k.kept, t)
		}
	}
}
