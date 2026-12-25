package natsmon

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
)

// Reading is what the servers say at one moment.
type Reading struct {
	Servers  []ServerReading
	Accounts []*server.AccountStat // one a server and account
	Streams  []StreamReading       // from the server that leads each
}

// ServerReading is one server's own figures.
type ServerReading struct {
	Name  string
	Stats server.ServerStats
}

// StreamReading is a stream with its consumers.
type StreamReading struct {
	Account string
	server.StreamDetail
}

// unnamed is what a server is called whose configuration gives it no name.
const unnamed = "nats"

// named is what a server is called. One without a name calls itself by its
// id, which is another at each start, so its figures would seem to be those
// of a new server while the old one went silent (forge 099-046).
func named(name string) string {
	if name == "" || nkeys.IsValidPublicServerKey(name) {
		return unnamed
	}
	return name
}

// name gives every server a name that lasts, no two the same: several
// without one are nats, nats-2 and so on.
func (r *Reading) name() {
	slices.SortStableFunc(r.Servers, func(a, b ServerReading) int { return strings.Compare(a.Name, b.Name) })
	taken := map[string]bool{}
	for _, s := range r.Servers {
		if named(s.Name) == s.Name {
			taken[s.Name] = true
		}
	}
	for i := range r.Servers {
		s := &r.Servers[i]
		if named(s.Name) == s.Name {
			continue
		}
		name := unnamed
		for n := 2; taken[name]; n++ {
			name = fmt.Sprintf("%s-%d", unnamed, n)
		}
		s.Name, taken[name] = name, true
	}
}

// Source reads the servers.
type Source interface {
	Read(ctx context.Context) (*Reading, error)
}

// page is how many accounts are asked for at once: a tenant's streams are
// some 100 KB.
const page = 20

// what is asked of JetStream. The configurations hold the descriptions.
func jsz(offset int) server.JSzOptions {
	return server.JSzOptions{Accounts: true, Streams: true, Consumer: true, Config: true, StreamLeaderOnly: true, Offset: offset, Limit: page}
}

func (r *Reading) take(accounts []*server.AccountDetail) {
	for _, a := range accounts {
		for _, s := range a.Streams {
			r.Streams = append(r.Streams, StreamReading{Account: a.Name, StreamDetail: s})
		}
	}
}

// System asks a deployment's servers, all of them, as a user of its system
// account: one request answers for every tenant's account. It never asks
// for connections with their sign-ins, which hold tokens.
type System struct{ Conn *nats.Conn }

// Read implements Source.
func (s System) Read(ctx context.Context) (*Reading, error) {
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	r := &Reading{}
	// every server answers; how many there are is not known before
	n, err := s.ask(ctx, "SERVER.PING.STATSZ", nil, 0, func(raw []byte) error {
		var m server.ServerStatsMsg
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		r.Servers = append(r.Servers, ServerReading{m.Server.Name, m.Stats})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, log.Code("nats_silent").Errorf("no NATS server answered the system account")
	}
	if _, err := s.ask(ctx, "ACCOUNT.PING.STATZ", nil, n, func(raw []byte) error {
		var m struct {
			Data *server.AccountStatz `json:"data"`
		}
		if err := json.Unmarshal(raw, &m); err != nil || m.Data == nil {
			return err
		}
		r.Accounts = append(r.Accounts, m.Data.Accounts...)
		return nil
	}); err != nil {
		return nil, err
	}
	for offset, more := 0, true; more; offset += page {
		more = false
		if _, err := s.ask(ctx, "SERVER.PING.JSZ", jsz(offset), n, func(raw []byte) error {
			var m server.ServerAPIJszResponse
			if err := json.Unmarshal(raw, &m); err != nil {
				return err
			}
			if m.Error != nil {
				return log.Code("nats_refused").Errorf("NATS: %s", m.Error.Description)
			}
			if m.Data != nil {
				r.take(m.Data.AccountDetails)
				more = more || len(m.Data.AccountDetails) == page
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// ask sends every server a request and reads want answers; with 0, those
// that come until no more do for a moment.
func (s System) ask(ctx context.Context, what string, req any, want int, read func([]byte) error) (int, error) {
	inbox := s.Conn.NewRespInbox()
	sub, err := s.Conn.SubscribeSync(inbox)
	if err != nil {
		return 0, log.Wrap(err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	_ = sub.SetPendingLimits(-1, -1)
	var body []byte
	if req != nil {
		body, _ = json.Marshal(req)
	}
	if err := s.Conn.PublishRequest("$SYS.REQ."+what, inbox, body); err != nil {
		return 0, log.Wrap(err)
	}
	n := 0
	for want == 0 || n < want {
		one, stop := ctx, context.CancelFunc(func() {})
		if want == 0 {
			wait := 2 * time.Second
			if n > 0 {
				wait = 250 * time.Millisecond
			}
			one, stop = context.WithTimeout(ctx, wait)
		}
		m, err := sub.NextMsgWithContext(one)
		stop()
		if err != nil {
			if want == 0 && ctx.Err() == nil {
				break
			}
			return n, log.Wrapf(err, "%d of %d NATS servers answered %s", n, want, what)
		}
		if len(m.Data) == 0 && m.Header.Get("Status") != "" {
			return n, log.Code("not_system").Errorf("this NATS user is not in the system account")
		}
		if err := read(m.Data); err != nil {
			return n, log.Wrapf(err, "read NATS's answer to %s", what)
		}
		n++
	}
	return n, nil
}

// Embedded reads the server that runs in this process (development).
type Embedded struct{ Server *server.Server }

// Read implements Source.
func (e Embedded) Read(context.Context) (*Reading, error) {
	v, err := e.Server.Varz(nil)
	if err != nil {
		return nil, log.Wrap(err)
	}
	r := &Reading{Servers: []ServerReading{{v.Name, server.ServerStats{
		Start: v.Start, Mem: v.Mem, Cores: v.Cores, CPU: v.CPU, Connections: v.Connections, TotalConnections: v.TotalConnections,
		NumSubs: v.Subscriptions, SlowConsumers: v.SlowConsumers, JetStream: &v.JetStream,
		Sent:     server.DataStats{MsgBytes: server.MsgBytes{Msgs: v.OutMsgs, Bytes: v.OutBytes}},
		Received: server.DataStats{MsgBytes: server.MsgBytes{Msgs: v.InMsgs, Bytes: v.InBytes}},
	}}}}
	if a, err := e.Server.AccountStatz(nil); err == nil {
		r.Accounts = a.Accounts
	}
	for offset := 0; ; offset += page {
		o := jsz(offset)
		j, err := e.Server.Jsz(&o)
		if err != nil {
			return nil, log.Wrap(err)
		}
		r.take(j.AccountDetails)
		if len(j.AccountDetails) < page {
			return r, nil
		}
	}
}
