package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

const (
	// Remind is how long an urgent alert may go unseen before everybody is
	// told again, MaxReminders times at most.
	Remind       = 30 * time.Minute
	MaxReminders = 2
	// giveUp is how long sending is tried again when no mail got through.
	giveUp = 10 * time.Minute
)

// ErrNoMail is a deployment that sends no mail.
var ErrNoMail = errors.New("the deployment has no mail sender yet: choose one in Settings")

type quiet struct {
	Reason  string    `json:"reason"`
	Rule    string    `json:"rule"`
	Machine string    `json:"machine"`
	Until   time.Time `json:"until"`
}

func (q quiet) covers(a alert, now time.Time) bool {
	return now.Before(q.Until) && (q.Rule == "" || q.Rule == a.Rule) &&
		(q.Machine == "" || q.Machine == a.Labels["machine"] || q.Machine == a.Labels["instance"])
}

type contact struct {
	Name    string   `json:"name"`
	Email   string   `json:"email"`
	Order   string   `json:"order"`
	Alerts  string   `json:"alerts"`
	After   *float64 `json:"after"`
	Enabled bool     `json:"enabled"`
}

func (c contact) after() time.Duration {
	if c.After == nil {
		return 15 * time.Minute
	}
	return time.Duration(*c.After * float64(time.Minute))
}

// wants says whether a contact is mailed about an alert at all.
func (c contact) wants(a alert) bool {
	return c.Enabled && c.Email != "" && (c.Alerts == "all" || c.Alerts != "outages" && a.Severity == urgent)
}

// What there may be to say about an alert.
const (
	opened   = "open"
	reminded = "again"
	unseen   = "unseen" // a backup's turn
	ended    = "end"
)

type news struct {
	alert alert
	event string
}

// key makes telling the same thing again change nothing.
func (n news) key() string {
	switch n.event {
	case reminded:
		return n.alert.ID + ":" + n.event + text(n.alert.Reminders+1)
	case opened:
		return n.alert.ID + ":" + n.event + ":" + n.alert.Severity
	}
	return n.alert.ID + ":" + n.event
}

func hashOf(all []news) string {
	keys := make([]string, len(all))
	for i, n := range all {
		keys[i] = n.key()
	}
	slices.Sort(keys)
	return ctl.ScriptKey(ctl.HashOf([]byte(strings.Join(keys, "\n"))))[7:31]
}

// tell says what has not been said yet, then writes down that it was. A
// process that stops in between says it again, to nobody twice: each
// notification and mail has a key of what it says.
func (e *Engine) tell(ctx context.Context, rules []Rule, now time.Time) error {
	d := e.Deps.Records
	if err := d.Projections.Settle(ctx, rootArgs(ctx).Principal.TenantID, "records.record"); err != nil {
		return log.Wrap(err)
	}
	open, err := read[alert](ctx, d, data.Query{Entity: EntityAlert, Filter: &data.Filter{Field: "state", Op: "in", Value: json.RawMessage(`["open","seen"]`)}})
	if err != nil {
		return err
	}
	over, err := read[alert](ctx, d, data.Query{Entity: EntityAlert, Filter: &data.Filter{Field: "closedAt", Op: "gte", Value: stamp(now.Add(-time.Hour))}})
	if err != nil {
		return err
	}
	quiets, err := read[quiet](ctx, d, data.Query{Entity: EntityQuiet})
	if err != nil {
		return err
	}
	contacts, err := read[contact](ctx, d, data.Query{Entity: EntityContact})
	if err != nil {
		return err
	}
	pause := ""
	if e.Deps.Pause != nil && len(open) > 0 {
		pause = e.Deps.Pause(ctx, now)
	}
	var errs []error
	var all []news
	for _, a := range open {
		why := pause
		for _, q := range quiets {
			if why == "" && q.covers(a, now) {
				why = q.Reason
			}
		}
		if why != a.HeldBack {
			errs = append(errs, update(ctx, d, EntityAlert, a.ID, "mon-held-"+a.ID+"-"+text(int(now.Unix())), map[string]any{"heldBack": why}))
		}
		if why != "" || a.State == "seen" {
			continue
		}
		if a.ToldAt == nil {
			all = append(all, news{a, opened})
			continue
		}
		if a.Severity != urgent {
			continue
		}
		last := *a.ToldAt
		if a.RemindedAt != nil {
			last = *a.RemindedAt
		}
		if a.Reminders < MaxReminders && now.Sub(last) >= Remind {
			all = append(all, news{a, reminded})
		} else if slices.ContainsFunc(contacts, func(c contact) bool { return due(c, a, now) }) {
			all = append(all, news{a, unseen})
		}
	}
	for _, a := range over {
		if a.State == "closed" && a.ToldAt != nil && a.EndToldAt == nil && a.Ending != "off" {
			all = append(all, news{a, ended})
		}
	}
	if len(all) == 0 {
		return errors.Join(errs...)
	}
	errs = append(errs, e.notify(ctx, all, rules))
	mailed, backed, problems := e.mail(ctx, all, contacts, rules, now)
	for _, n := range all {
		a := n.alert
		set := map[string]any{}
		problem := problems[a.ID]
		set["mailProblem"] = problem
		if problem != "" && !mailed[a.ID] && problem != ErrNoMail.Error() && now.Sub(started(n)) < giveUp {
			errs = append(errs, update(ctx, d, EntityAlert, a.ID, "mon-mail-"+a.ID+"-"+text(int(now.Unix())), set))
			continue // nobody got it: tried again at the next look
		}
		if backed[a.ID] {
			set["backupAt"] = now.UTC()
		}
		switch n.event {
		case opened:
			set["toldAt"] = now.UTC()
		case reminded:
			set["reminders"], set["remindedAt"] = a.Reminders+1, now.UTC()
		case unseen:
			set["backupAt"] = now.UTC() // or its turn would never end
		case ended:
			set["endToldAt"] = now.UTC()
		}
		errs = append(errs, update(ctx, d, EntityAlert, a.ID, "mon-told-"+n.key()+"-"+text(int(now.Unix())), set))
	}
	return errors.Join(errs...)
}

// started is when an alert's news became news.
func started(n news) time.Time {
	a := n.alert
	switch {
	case n.event == ended && a.ClosedAt != nil:
		return *a.ClosedAt
	case n.event == reminded && a.RemindedAt != nil:
		return a.RemindedAt.Add(Remind)
	case n.event == reminded && a.ToldAt != nil:
		return a.ToldAt.Add(Remind)
	case n.event == unseen && a.ToldAt != nil:
		return a.ToldAt.Add(15 * time.Minute)
	}
	return a.OpenedAt
}

// due says whether it is a backup's turn: the alert has gone unseen for as
// long as they are to wait, and they were not mailed since.
func due(c contact, a alert, now time.Time) bool {
	if c.Order != "backup" || !c.wants(a) || a.ToldAt == nil {
		return false
	}
	turn := a.ToldAt.Add(c.after())
	if a.BackupAt != nil && (a.MailProblem != "" || !a.BackupAt.Before(turn)) {
		return false // mailed already, or in the main contact's place
	}
	return !now.Before(turn)
}

// notify tells whoever may operate the deployment, inside Axiom: one
// notification for each rule, however many things break it.
func (e *Engine) notify(ctx context.Context, all []news, rules []Rule) error {
	if e.Deps.Recipients == nil {
		return nil
	}
	groups, order := map[string][]news{}, []string{}
	for _, n := range all {
		if n.event == unseen {
			continue // the backup contacts' only
		}
		k := n.event + " " + n.alert.Rule
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], n)
	}
	if len(order) == 0 {
		return nil
	}
	to := e.Deps.Recipients(ctx)
	if len(to) == 0 {
		return nil
	}
	var errs []error
	for _, k := range order {
		g := groups[k]
		body := strings.Join(about(g), "; ")
		if a := g[0].alert; len(g) == 1 && a.Detail != "" && g[0].event == opened {
			// What the log says is seldom plain by itself: say what it means
			if advice := adviceOf(rules, a.Rule); advice != "" {
				body = strings.TrimPrefix(body+". "+advice, ". ")
			}
		}
		_, fail := notifications.Notify(rootArgs(ctx), e.Deps.Records, notifications.Notification{
			Recipients: to, App: "monitoring", Kind: "alert", Title: headline(g), Body: body,
			Link: "workbench:monAlert/" + g[0].alert.ID, Key: "monitoring:" + hashOf(g),
		})
		if fail != nil {
			errs = append(errs, log.Code("not_told").Errorf("cannot notify of an alert: %s", fail.Message))
		}
	}
	return errors.Join(errs...)
}

// adviceOf is what a rule says to do.
func adviceOf(rules []Rule, id string) string {
	if i := slices.IndexFunc(rules, func(r Rule) bool { return r.ID == id }); i >= 0 {
		return rules[i].Advice
	}
	return ""
}

// headline is one rule's news in a line.
func headline(g []news) string {
	a := g[0].alert
	t := a.Title
	switch {
	case len(g) > 1:
		t += fmt.Sprintf(" (%d)", len(g))
	case a.Detail != "": // the log's words, rather than the code they are filed under
		t += ": " + cut(a.Detail, 120)
	case a.Subject != "":
		t += ": " + a.Subject
	}
	switch g[0].event {
	case ended:
		return "Over: " + t
	case reminded, unseen:
		return "Still open: " + t
	}
	if slices.ContainsFunc(g, func(n news) bool { return n.alert.Severity == urgent }) {
		return "Urgent: " + t
	}
	return t
}

// about says what each alert is about, and its figure.
func about(g []news) []string {
	out := make([]string, 0, len(g))
	for _, n := range g {
		a := n.alert
		parts := []string{}
		if a.Detail != "" {
			if len(g) > 1 {
				parts = append(parts, cut(a.Detail, 120))
			}
			if a.Subject != "" {
				parts = append(parts, "logged as "+a.Subject)
			}
		} else if a.Subject != "" && len(g) > 1 { // else the headline names it
			parts = append(parts, a.Subject)
		}
		switch {
		case n.event == ended && a.Ending == "noFigures":
			parts = append(parts, "no longer measured")
		case n.event == ended && a.ClosedAt != nil:
			parts = append(parts, "lasted "+figures.Lasted(a.ClosedAt.Sub(a.Since)))
		case a.ValueText != "" && a.ValueText != "1": // a yes says nothing more
			parts = append(parts, a.ValueText)
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, ", "))
		}
	}
	return out
}

// mail sends each contact one mail of all that is news to them. It gives
// the alerts somebody was mailed about, those a backup was, and what went
// wrong.
func (e *Engine) mail(ctx context.Context, all []news, contacts []contact, rules []Rule, now time.Time) (mailed, backed map[string]bool, problems map[string]string) {
	mailed, backed, problems = map[string]bool{}, map[string]bool{}, map[string]string{}
	if e.Deps.Mail == nil {
		return
	}
	send := func(c contact, mine []news) {
		if len(mine) == 0 {
			return
		}
		m := e.letter(c, mine, rules)
		own, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		if err := e.Deps.Mail(own, m); err != nil {
			log.Warn(ctx, "an alert's mail was not sent: %v", err)
			why := "The mail to " + c.Name + " was not sent"
			if errors.Is(err, ErrNoMail) {
				why = ErrNoMail.Error()
			}
			for _, n := range mine {
				problems[n.alert.ID] = why
			}
			return
		}
		for _, n := range mine {
			mailed[n.alert.ID] = true
			if c.Order == "backup" {
				backed[n.alert.ID] = true
			}
		}
	}
	pick := func(c contact, want func(news) bool) (out []news) {
		for _, n := range all {
			if c.wants(n.alert) && want(n) {
				out = append(out, n)
			}
		}
		return
	}
	mains := false
	for _, c := range contacts {
		if c.Order != "backup" && c.Enabled {
			mains = true
			send(c, pick(c, func(n news) bool { return n.event != unseen }))
		}
	}
	for _, c := range contacts {
		if c.Order == "backup" {
			send(c, pick(c, func(n news) bool {
				a := n.alert
				switch n.event {
				case opened: // at once where nobody else got it
					return !mains || problems[a.ID] != "" && !mailed[a.ID]
				case unseen:
					return due(c, a, now)
				case ended:
					return a.BackupAt != nil
				}
				return true
			}))
		}
	}
	return
}

// letter is one contact's mail.
func (e *Engine) letter(c contact, mine []news, rules []Rule) Message {
	host := strings.TrimPrefix(strings.TrimPrefix(e.Deps.Address, "https://"), "http://")
	if host, _, _ = strings.Cut(host, "/"); host == "" {
		host = "axiom"
	}
	host, _, _ = strings.Cut(host, ":")
	m := Message{ID: "alert-" + hashOf(mine) + "@" + host, To: c.Email, Subject: "Axiom: " + headline(mine[:1])}
	if len(mine) > 1 {
		m.Subject += fmt.Sprintf(" and %d more", len(mine)-1)
	}
	var b strings.Builder
	if mine[0].event == unseen {
		b.WriteString("Nobody has marked this seen yet, so you are told as the backup.\n\n")
	}
	for _, n := range mine {
		a := n.alert
		b.WriteString(headline([]news{n}) + "\n")
		if n.event == ended {
			b.WriteString(strings.Join(about([]news{n}), "") + "\n\n")
			continue
		}
		if a.Detail != "" {
			b.WriteString("The log says: " + a.Detail + "\n")
			if a.Subject != "" {
				b.WriteString("It is logged as " + a.Subject + ".\n")
			}
		}
		if a.ValueText != "" && a.ValueText != "1" {
			b.WriteString("It was " + a.ValueText + " when the alert opened.\n")
		}
		b.WriteString("Since " + a.Since.UTC().Format("Monday 15:04") + " UTC.\n")
		if advice := adviceOf(rules, a.Rule); advice != "" {
			b.WriteString("\nWhat to do:\n" + advice + "\n")
		}
		if e.Deps.Address != "" {
			b.WriteString("\n" + strings.TrimRight(e.Deps.Address, "/") + "/workbench?app=monitoringapp&route=/alert/" + a.ID + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("Mark it seen in Monitoring, Alerts, and nobody is reminded. Who is told is set in Infrastructure, Alerts.\n")
	m.Body = b.String()
	return m
}
