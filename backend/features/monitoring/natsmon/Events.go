package natsmon

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

// one queue group, so one process logs what NATS tells every process.
const group = "natsmon"

// notes logs what happens on NATS, the same thing at most once a minute.
type notes struct {
	mu   sync.Mutex
	last map[string]time.Time
	held map[string]int
}

// again is whether key may be said now, and how many times it was not.
func (n *notes) again(key string) (bool, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.last[key]) < time.Minute {
		n.held[key]++
		return false, 0
	}
	if len(n.last) > 1000 {
		clear(n.last)
		clear(n.held)
	}
	held := n.held[key]
	n.last[key], n.held[key] = time.Now(), 0
	return true, held
}

// listen makes log records of what NATS tells of: sign-ins it refused,
// connections it cut for being slow, servers that stop, and consumers that
// gave a message up or lost their servers. Never a sign-in itself.
func listen(ctx context.Context, system, services *nats.Conn) {
	n := &notes{last: map[string]time.Time{}, held: map[string]int{}}
	var subs []*nats.Subscription
	on := func(nc *nats.Conn, subject string, fn func(m *nats.Msg)) {
		if nc == nil {
			return
		}
		s, err := nc.QueueSubscribe(subject, group, fn)
		if err != nil {
			log.Error(ctx, err, "NATS's events %s cannot be followed", subject)
			return
		}
		subs = append(subs, s)
	}
	client := func(m *nats.Msg) (e server.DisconnectEventMsg, name string) {
		_ = json.Unmarshal(m.Data, &e)
		if name = e.Client.Name; name == "" {
			name = "without a name"
		}
		return e, name
	}
	on(system, "$SYS.SERVER.*.CLIENT.AUTH.ERR", func(m *nats.Msg) {
		e, name := client(m)
		if ok, held := n.again("auth/" + e.Client.Host + "/" + name); ok {
			log.With("server", named(e.Server.Name)).With("client", name).With("address", e.Client.Host).With("more", held).
				Warn(ctx, "NATS refused the sign-in of a client %s: %s", name, e.Reason)
		}
	})
	on(system, "$SYS.ACCOUNT.*.DISCONNECT", func(m *nats.Msg) {
		e, name := client(m)
		if !strings.HasPrefix(e.Reason, "Slow Consumer") {
			return
		}
		if ok, held := n.again("slow/" + e.Client.Account + "/" + name); ok {
			log.With("server", named(e.Server.Name)).With("client", name).With("account", e.Client.NameTag).With("more", held).
				Warn(ctx, "NATS cut the connection of %s, which did not keep up: %s", name, e.Reason)
		}
	})
	on(system, "$SYS.SERVER.*.SHUTDOWN", func(m *nats.Msg) {
		e, _ := client(m)
		name := named(e.Server.Name)
		log.With("server", name).Warn(ctx, "the NATS server %s stopped", name)
	})
	for subject, what := range map[string]string{
		"$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.>": "gave up a message after its last try",
		"$JS.EVENT.ADVISORY.CONSUMER.QUORUM_LOST.>":    "has too few servers left to go on",
		"$JS.EVENT.ADVISORY.STREAM.QUORUM_LOST.>":      "has too few servers left to go on",
	} {
		on(services, subject, func(m *nats.Msg) {
			var e struct {
				Stream   string `json:"stream"`
				Consumer string `json:"consumer"`
			}
			_ = json.Unmarshal(m.Data, &e)
			_, _, title := Describe(e.Stream, "")
			if e.Consumer != "" {
				title = e.Consumer + " on " + title
			}
			if ok, held := n.again(subject + "/" + e.Stream + "/" + e.Consumer); ok {
				log.With("stream", e.Stream).With("consumer", e.Consumer).With("more", held).Warn(ctx, "%s %s", title, what)
			}
		})
	}
	go func() {
		<-ctx.Done()
		for _, s := range subs {
			_ = s.Unsubscribe()
		}
	}()
}
