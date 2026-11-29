package teams

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams/botframework"
)

// Push (forge 26i): Graph's change notifications. When a trigger listens
// to a message event the Registrar subscribes to each of the team's
// channels (/teams/{team}/channels/{channel}/messages, replies included)
// and to the person's chats (/users/{id}/chats/getAllMessages), and to
// /teams/{team}/channels when one listens to channelChanged, each to the
// connection's hook URL with one clientState, the hook's secret; Graph
// checks the URL first with ?validationToken=, which the Challenger
// echoes. A chat message subscription lasts at most an hour, so the
// registration's RenewAt asks Reconcile for an Update RenewBefore ahead
// of the first to end, which renews each in place (PATCH
// expirationDateTime). Subscriptions are found by what Graph lists for
// the hook URL, not by kept ids, so one Graph dropped, or one remade on
// its subscriptionRemoved lifecycle notification, is never made twice:
// a renewal makes the missing ones and removes doubles. Lifecycle
// notifications come to the same URL with ?lifecycle= and the hook URL:
// reauthorizationRequired reauthorizes the subscription, subscriptionRemoved
// makes it again, missed is left to the next messages.list.

// DefaultSubscriptionTTL is how long a subscription is asked to last:
// under Graph's hour for chat messages.
const DefaultSubscriptionTTL = 55 * time.Minute

// DefaultRenewBefore is how long before the first subscription ends the
// registration is renewed: past Reconcile's minute and a slow pass.
const DefaultRenewBefore = 15 * time.Minute

// Events a trigger may listen to that the message subscriptions raise.
var messageEvents = []string{"messagePosted", "messageEdited", "messageDeleted", "reactionChanged"}

// subscription is one change notification subscription.
type subscription struct {
	ID       string    `json:"id"`
	Resource string    `json:"resource"`
	Expires  time.Time `json:"expires,omitzero"`
}

// registration is a registration's Data.
type registration struct {
	Subscriptions []subscription `json:"subscriptions"`
}

type registrar struct{ o Options }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// LifecycleURL is the URL Graph sends a hook's lifecycle notifications to.
func LifecycleURL(hook string) string {
	sep := "?"
	if strings.Contains(hook, "?") {
		sep = "&"
	}
	return hook + sep + "lifecycle=" + url.QueryEscape(hook)
}

func (r registrar) ttl() time.Duration {
	if r.o.SubscriptionTTL > 0 {
		return r.o.SubscriptionTTL
	}
	return DefaultSubscriptionTTL
}

func (r registrar) renewBefore() time.Duration {
	if r.o.RenewBefore > 0 {
		return r.o.RenewBefore
	}
	return DefaultRenewBefore
}

// Register makes the subscriptions under a new clientState.
func (r registrar) Register(ctx adapter.Context, conn adapter.Connection, hook string, events []string) (adapter.Registration, string, error) {
	secret := random(32)
	reg, err := r.sync(ctx, conn, hook, events, secret, true)
	return reg, secret, err
}

// Update renews the subscriptions in place, making the missing ones and
// removing the rest; with no kept clientState it makes them all again
// under a new one.
func (r registrar) Update(ctx adapter.Context, conn adapter.Connection, old adapter.Registration, hook string, events []string) (adapter.Registration, string, error) {
	st, err := readSettings(conn)
	if err != nil {
		return old, "", err
	}
	if st.HookSecret == "" {
		secret := random(32)
		reg, err := r.sync(ctx, conn, hook, events, secret, true)
		if err != nil {
			return old, "", err
		}
		return reg, secret, nil
	}
	reg, err := r.sync(ctx, conn, hook, events, st.HookSecret, false)
	if err != nil {
		return old, "", err
	}
	return reg, "", nil
}

// Unregister removes the subscriptions.
func (r registrar) Unregister(ctx adapter.Context, conn adapter.Connection, reg adapter.Registration) error {
	var data registration
	_ = json.Unmarshal(reg.Data, &data)
	x, err := Open(conn, r.o)
	if err != nil {
		ctx.Log.Warn(ctx, "the change subscriptions could not be removed and will expire: %v", err)
		return nil
	}
	for _, s := range data.Subscriptions {
		x.unsubscribe(ctx, s.ID)
	}
	return nil
}

// gSubscription is a Graph subscription.
type gSubscription struct {
	ID                        string `json:"id"`
	Resource                  string `json:"resource"`
	ChangeType                string `json:"changeType"`
	NotificationURL           string `json:"notificationUrl"`
	LifecycleNotificationURL  string `json:"lifecycleNotificationUrl,omitempty"`
	ExpirationDateTime        string `json:"expirationDateTime"`
	ClientState               string `json:"clientState,omitempty"`
	LatestSupportedTLSVersion string `json:"latestSupportedTlsVersion,omitempty"`
}

// resources are the resources the listened events need.
func (x *Session) resources(ctx adapter.Context, events []string) ([]string, error) {
	var out []string
	listens := func(names ...string) bool {
		for _, n := range names {
			if slices.Contains(events, n) {
				return true
			}
		}
		return false
	}
	if listens(messageEvents...) {
		if x.team != "" {
			t, _ := x.teamPath()
			chs, err := all[gChannel](x, ctx, "listing the team's channels", t+"/channels", 10)
			if err != nil {
				return nil, err
			}
			for _, c := range chs {
				if !c.IsArchived {
					out = append(out, t+"/channels/"+c.ID+"/messages")
				}
			}
		}
		self, err := x.me(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, "/users/"+self.ID+"/chats/getAllMessages")
	}
	if listens("channelChanged") && x.team != "" {
		t, _ := x.teamPath()
		out = append(out, t+"/channels")
	}
	return out, nil
}

// subscribe makes one subscription.
func (x *Session) subscribe(ctx adapter.Context, hook, resource, secret string, expires time.Time) (subscription, error) {
	body := gSubscription{ChangeType: "created,updated,deleted", NotificationURL: hook, LifecycleNotificationURL: LifecycleURL(hook), Resource: resource,
		ExpirationDateTime: expires.Format(time.RFC3339), ClientState: secret, LatestSupportedTLSVersion: "v1_2"}
	var got gSubscription
	if _, err := x.send(ctx, "subscribing to "+resource, http.MethodPost, "/subscriptions", body, &got); err != nil {
		return subscription{}, err
	}
	return subscription{ID: got.ID, Resource: resource, Expires: parseTime(got.ExpirationDateTime, expires)}, nil
}

// unsubscribe removes one; one Graph no longer knows is removed already,
// and one that cannot be removed expires on its own.
func (x *Session) unsubscribe(ctx adapter.Context, id string) {
	if _, err := x.send(ctx, "removing a change subscription", http.MethodDelete, "/subscriptions/"+url.PathEscape(id), nil, nil); err != nil && codeOf(err) != connectors.CodeNotFound {
		ctx.Log.Warn(ctx, "change subscription %s could not be removed and will expire: %v", id, err)
	}
}

// ours are the subscriptions Graph lists for a hook URL.
func (x *Session) ours(ctx adapter.Context, hook string) ([]gSubscription, error) {
	subs, err := all[gSubscription](x, ctx, "listing the change subscriptions", "/subscriptions", 10)
	if err != nil {
		return nil, err
	}
	var out []gSubscription
	for _, s := range subs {
		if s.NotificationURL == hook {
			out = append(out, s)
		}
	}
	return out, nil
}

// sync makes the subscriptions at hook what the events need, renewing
// those Graph has (or, fresh, making them all again under secret);
// when one cannot be made, those it made are removed.
func (r registrar) sync(ctx adapter.Context, conn adapter.Connection, hook string, events []string, secret string, fresh bool) (adapter.Registration, error) {
	x, err := Open(conn, r.o)
	if err != nil {
		return adapter.Registration{}, err
	}
	want, err := x.resources(ctx, events)
	if err != nil {
		return adapter.Registration{}, err
	}
	have, err := x.ours(ctx, hook)
	if err != nil {
		return adapter.Registration{}, err
	}
	expires := r.o.now().Add(r.ttl()).UTC()
	byResource := map[string]gSubscription{}
	var extra []string
	for _, s := range have {
		if _, dup := byResource[s.Resource]; dup || fresh || !slices.Contains(want, s.Resource) {
			extra = append(extra, s.ID)
			continue
		}
		byResource[s.Resource] = s
	}
	var subs, made []subscription
	fail := func(err error) (adapter.Registration, error) {
		for _, s := range made {
			x.unsubscribe(ctx, s.ID)
		}
		return adapter.Registration{}, err
	}
	for _, res := range want {
		if s, ok := byResource[res]; ok {
			var got gSubscription
			_, err := x.send(ctx, "renewing a change subscription", http.MethodPatch, "/subscriptions/"+url.PathEscape(s.ID),
				map[string]string{"expirationDateTime": expires.Format(time.RFC3339)}, &got)
			switch {
			case err == nil:
				subs = append(subs, subscription{ID: s.ID, Resource: res, Expires: parseTime(got.ExpirationDateTime, expires)})
				continue
			case codeOf(err) != connectors.CodeNotFound:
				return fail(err)
			}
			// Graph dropped it meanwhile: make it again below.
		}
		s, err := x.subscribe(ctx, hook, res, secret, expires)
		if err != nil {
			return fail(err)
		}
		made = append(made, s)
		subs = append(subs, s)
	}
	for _, id := range extra {
		x.unsubscribe(ctx, id)
	}
	reg := adapter.Registration{ID: "teams:" + conn.ID}
	for _, s := range subs {
		if !s.Expires.IsZero() && (reg.ExpiresAt.IsZero() || s.Expires.Before(reg.ExpiresAt)) {
			reg.ExpiresAt = s.Expires
		}
	}
	if !reg.ExpiresAt.IsZero() {
		reg.RenewAt = reg.ExpiresAt.Add(-r.renewBefore())
	}
	reg.Data, _ = json.Marshal(registration{Subscriptions: subs})
	return reg, nil
}

func parseTime(s string, def time.Time) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	return def
}

type receiver struct {
	o  Options
	bf *botframework.Verifier
}

// Challenge answers Graph's check of a new subscription's URL (and its
// lifecycle URL): the validationToken it sent, as plain text.
func (receiver) Challenge(cb adapter.Callback) (adapter.Answer, bool) {
	q, err := url.ParseQuery(cb.Query)
	if err != nil {
		return adapter.Answer{}, false
	}
	tok := q.Get("validationToken")
	if tok == "" || len(tok) > adapter.MaxAnswer {
		return adapter.Answer{}, false
	}
	return adapter.Answer{ContentType: "text/plain", Body: tok}, true
}

// notification is a change or lifecycle notification.
type notification struct {
	SubscriptionID string `json:"subscriptionId"`
	ChangeType     string `json:"changeType"`
	LifecycleEvent string `json:"lifecycleEvent"`
	Resource       string `json:"resource"`
	ResourceData   struct {
		ID string `json:"id"`
	} `json:"resourceData"`
}

var (
	reChannelMsg = regexp.MustCompile(`(?i)^/?teams\('([^']+)'\)/channels\('([^']+)'\)/messages\('([^']+)'\)(?:/replies\('([^']+)'\))?$`)
	reChatMsg    = regexp.MustCompile(`(?i)^/?chats\('([^']+)'\)/messages\('([^']+)'\)$`)
	reChannel    = regexp.MustCompile(`(?i)^/?teams\('([^']+)'\)/channels\('([^']+)'\)$`)
)

// short is a channel's short hash, so message ids of two channels never
// meet in an event id.
func short(channel string) string {
	sum := sha256.Sum256([]byte(channel))
	return hex.EncodeToString(sum[:4])
}

func hashID(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + hex.EncodeToString(sum[:12])
}

// editWindow is how close an edit's time is to the last change for that
// change to be the edit (a reaction changes lastModifiedDateTime alone).
const editWindow = 2 * time.Second

// Receive checks every notification's clientState, then gives each
// change as chat.messaging's event, reading the message from Graph:
// created is messagePosted, an update whose edit time is the change's
// is messageEdited, any other update gives its reactions as
// reactionChanged (added; a reaction taken back is seen by the next
// messages.list), deleted (or a message read deleted) messageDeleted, a
// channel's change channelChanged. Event ids come from what happened (the
// channel's hash with the message and its edit time; a reaction's user,
// emoji and time), so a notification Graph sends again is one event.
func (r receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(cb.Header.Get("Authorization"), "Bearer ") { // a Bot Framework activity (26j-3d)
		return r.activity(ctx, st, cb)
	}
	if err := verify.Verify(verify.GraphClientState, st.HookSecret, cb.Header, cb.Body, cb.ReceivedAt); err != nil {
		return nil, connectors.Errorf(connectors.CodeAuth, "the notification's clientState: %v", err)
	}
	var body struct {
		Value []notification `json:"value"`
	}
	if err := json.Unmarshal(cb.Body, &body); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the notifications are not readable")
	}
	at := cb.ReceivedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	x, err := Open(conn, r.o)
	if err != nil {
		return nil, err
	}
	q, _ := url.ParseQuery(cb.Query)
	var out []adapter.Event
	mk := func(name, id, channel string, payload map[string]any) {
		payload["id"], payload["channel"] = id, channel
		raw, _ := json.Marshal(payload)
		out = append(out, adapter.Event{Contract: messaging.ContractRef, Name: name, ID: id, Payload: raw, At: at})
	}
	for _, n := range body.Value {
		if n.LifecycleEvent != "" {
			if err := x.lifecycle(ctx, n, q.Get("lifecycle"), st.HookSecret); err != nil {
				return nil, err
			}
			continue
		}
		var channel, thread, msg string
		if m := reChannelMsg.FindStringSubmatch(n.Resource); m != nil {
			channel, msg = m[2], m[3]
			if m[4] != "" {
				thread, msg = m[3], m[4]
			}
		} else if m := reChatMsg.FindStringSubmatch(n.Resource); m != nil {
			channel, msg = m[1], m[2]
		} else if m := reChannel.FindStringSubmatch(n.Resource); m != nil {
			mk("channelChanged", hashID("c-", n.SubscriptionID, n.ChangeType, m[2], at.UTC().Format(time.RFC3339)), m[2], map[string]any{})
			continue
		} else {
			ctx.Log.Debug(ctx, "a notification for %q is not one chat.teams follows", n.Resource)
			continue
		}
		id := msg
		if thread != "" {
			id = thread + "_" + msg
		}
		base := short(channel) + "-" + strings.ReplaceAll(id, "_", "-")
		if strings.EqualFold(n.ChangeType, "deleted") {
			mk("messageDeleted", "d-"+base, channel, map[string]any{"message": id})
			continue
		}
		m, err := x.get(ctx, channel, id)
		if codeOf(err) == connectors.CodeNotFound || (err == nil && m.gone()) {
			mk("messageDeleted", "d-"+base, channel, map[string]any{"message": id})
			continue
		}
		if err != nil {
			return nil, err
		}
		if !m.shown() {
			continue
		}
		cm := convert(m, channel, thread)
		if strings.EqualFold(n.ChangeType, "created") {
			mk("messagePosted", "p-"+base, channel, map[string]any{"message": cm})
			continue
		}
		edited := m.LastEditedDateTime != nil && *m.LastEditedDateTime != ""
		if edited {
			e, err1 := time.Parse(time.RFC3339Nano, *m.LastEditedDateTime)
			c, err2 := time.Parse(time.RFC3339Nano, m.LastModifiedDateTime)
			if err1 == nil && err2 == nil && c.Sub(e) < editWindow && e.Sub(c) < editWindow {
				mk("messageEdited", "e-"+base+"-"+itoa(e.UnixNano()), channel, map[string]any{"message": cm})
				continue
			}
		}
		for _, rc := range m.Reactions {
			name := reactionName(rc.ReactionType)
			mk("reactionChanged", hashID("r-", channel, id, rc.User.User.ID, name, rc.CreatedDateTime), channel,
				map[string]any{"message": id, "emoji": name, "user": rc.User.User.ID, "added": true})
		}
	}
	return out, nil
}

// lifecycle acts on a lifecycle notification: reauthorizationRequired
// reauthorizes the subscription, subscriptionRemoved makes it again at
// the hook URL the lifecycle URL carries, missed is left to the next
// messages.list (the bridge's next pull).
func (x *Session) lifecycle(ctx adapter.Context, n notification, hook, secret string) error {
	switch n.LifecycleEvent {
	case "reauthorizationRequired":
		if _, err := x.send(ctx, "reauthorizing a change subscription", http.MethodPost, "/subscriptions/"+url.PathEscape(n.SubscriptionID)+"/reauthorize", nil, nil); err != nil && codeOf(err) != connectors.CodeNotFound {
			return err
		}
	case "subscriptionRemoved":
		if hook == "" || n.Resource == "" {
			ctx.Log.Warn(ctx, "subscription %s was removed; it is made again at the next renewal", n.SubscriptionID)
			return nil
		}
		res := n.Resource
		if !strings.HasPrefix(res, "/") {
			res = "/" + res
		}
		have, err := x.ours(ctx, hook)
		if err != nil {
			return err
		}
		for _, s := range have {
			if s.Resource == res {
				return nil // made again already
			}
		}
		ttl := x.o.SubscriptionTTL
		if ttl <= 0 {
			ttl = DefaultSubscriptionTTL
		}
		if _, err := x.subscribe(ctx, hook, res, secret, x.o.now().Add(ttl).UTC()); err != nil {
			return err
		}
	case "missed":
		ctx.Log.Info(ctx, "Graph missed notifications of subscription %s: the next messages.list catches up", n.SubscriptionID)
	}
	return nil
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
