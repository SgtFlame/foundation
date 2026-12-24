package impl

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/services/liveservice"
)

// A connection ends soon after its user's account is switched off, and no
// other is opened meanwhile (forge 77a-2).
func TestSwitchedOffAccountIsCutOff(t *testing.T) {
	was := barredEvery
	barredEvery = 20 * time.Millisecond
	var off atomic.Uint64
	liveservice.SetBarred(func(_ context.Context, p features.Principal) string {
		if p.UserID == off.Load() {
			return "this account is switched off"
		}
		return ""
	})
	t.Cleanup(func() { liveservice.SetBarred(nil); barredEvery = was })

	svc := guestCore(t)
	args := user()
	open := func() (guestConn, chan liveservice.ServeResponse) {
		sock := &chanSocket{in: make(chan []byte, 8), out: make(chan []byte, 64)}
		done := make(chan liveservice.ServeResponse, 1)
		go func() { done <- svc.Serve(liveservice.ServeArgs{ServiceArgs: args, Socket: sock}) }()
		return guestConn{t, sock}, done
	}
	c, done := open()
	c.expect("hello", "")
	time.Sleep(5 * barredEvery)
	c.send(liveservice.CommandFrame{ID: "1", Command: "test.increment", Target: "main"})
	c.expect("ack", "1")

	off.Store(args.Principal.UserID)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stayed open")
	}
	_, done = open()
	select {
	case r := <-done:
		if r.Common.Code != http.StatusForbidden || r.Common.Message != "this account is switched off" {
			t.Errorf("opened again: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a new connection was opened")
	}
}
