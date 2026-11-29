package adapter_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connectorstest"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
)

type tokenSession struct {
	token  string
	closed *atomic.Int32
}

func (s tokenSession) Call(adapter.Context, string, json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"token": s.token})
}

func (s tokenSession) Close() error { s.closed.Add(1); return nil }

// A session opened with an access token about to expire is opened again
// on its next call, which resolves (and so refreshes) the token; one with
// time left is kept (forge 28j).
func TestSessionReopenedBeforeTokenExpires(t *testing.T) {
	srv := natsd.StartTest(t)
	nc, err := srv.Connect("token-adapter")
	if err != nil {
		t.Fatal(err)
	}
	var resolves, closed atomic.Int32
	typ := connectors.Type{ID: "test.tokens", Contracts: []string{connectorstest.ContractRef}, Source: connectors.SourceBuiltin,
		Meta: connectors.Meta{Title: "Test tokens", Description: "Opens sessions with an access token. For tests only.", Tags: []string{"test"}}}
	o := adapter.Options{Name: "tokens", Types: []connectors.Type{typ}, Contracts: []connectors.Contract{connectorstest.Contract()},
		Impls: []adapter.Impl{{Type: typ.ID, Open: func(_ adapter.Context, conn adapter.Connection) (adapter.Session, error) {
			var st struct{ AccessToken string }
			_ = json.Unmarshal(conn.Settings, &st)
			return tokenSession{token: st.AccessToken, closed: &closed}, nil
		}}},
		Resolve: func(_ context.Context, tenant uint64, typ, connection string) (adapter.Connection, error) {
			n := resolves.Add(1)
			left := time.Hour
			if n == 1 {
				left = 2 * time.Minute // inside TokenMargin
			}
			s, _ := json.Marshal(map[string]string{"accessToken": fmt.Sprintf("token-%d", n), "expiresAt": time.Now().Add(left).UTC().Format(time.RFC3339)})
			return adapter.Connection{ID: connection, Type: typ, Tenant: tenant, Settings: s}, nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- adapter.Serve(ctx, nc, o) }()
	t.Cleanup(func() {
		cancel()
		<-done
		nc.Close()
	})
	call := func() string {
		t.Helper()
		var rep connectors.Reply
		deadline := time.Now().Add(5 * time.Second)
		for {
			m := nats.NewMsg(connectors.CallSubject(1, typ.ID, "c1", "echo"))
			connectors.CallHeaders{CallID: fmt.Sprint(features.NewTSID()), Contract: connectorstest.ContractRef}.Set(m.Header)
			m.Data = []byte(`{}`)
			r, err := srv.Conn().RequestMsg(m, time.Second)
			if err == nil {
				_ = json.Unmarshal(r.Data, &rep)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no adapter answers: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if rep.Error != nil {
			t.Fatalf("call: %v", rep.Error)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(rep.Result, &out)
		return out.Token
	}
	if got := call(); got != "token-1" {
		t.Fatalf("first call used %q", got)
	}
	if got := call(); got != "token-2" {
		t.Fatalf("a call with the token about to expire used %q, want a session opened again with token-2", got)
	}
	if got := call(); got != "token-2" || resolves.Load() != 2 {
		t.Fatalf("a token with an hour left: %q after %d resolves", got, resolves.Load())
	}
	deadline := time.Now().Add(5 * time.Second)
	for closed.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("the replaced session was closed %d times", closed.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
