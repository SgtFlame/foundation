package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// The test goes to one address with fixed words, and says why it was not
// sent as the mail server did.
func TestMailTestCall(t *testing.T) {
	var sent []guest.Message
	var fails error
	call := mailTestCall(func(_ context.Context, m guest.Message) error { sent = append(sent, m); return fails })
	run := func(p foundation.Principal, args string) (*foundation.ServiceResponse, any) {
		var got any
		r := call.Run(live.CallRun{ServiceArgs: foundation.ServiceArgs{Ctx: context.Background(), Principal: p}, Args: json.RawMessage(args), Emit: func(_ string, d any) { got = d }})
		return r, got
	}
	me := foundation.LocalPrincipal()
	if r, got := run(me, `{"to":"me@example.com","body":"buy this"}`); r != nil || got != (mailTest{OK: true}) || len(sent) != 1 || sent[0].To != "me@example.com" || sent[0].Body == "buy this" {
		t.Fatalf("%+v %+v %+v", r, got, sent)
	}
	fails = errors.Join(errors.New("the deployment's mail sender failed"), connectors.Errorf(connectors.CodeAuth, "the server refused the password"))
	if r, got := run(me, `{"to":"me@example.com"}`); r != nil || got != (mailTest{Error: "the server refused the password"}) {
		t.Errorf("a refusal: %+v %+v", r, got)
	}
	for name, c := range map[string]struct {
		p    foundation.Principal
		args string
		code uint16
	}{
		"no address": {me, `{}`, 400},
		"a header":   {me, `{"to":"me@example.com\r\nBcc: x@example.com"}`, 400},
		"no sign-in": {foundation.AnonymousPrincipal(), `{"to":"me@example.com"}`, 403},
	} {
		if r, _ := run(c.p, c.args); r == nil || r.Code != c.code {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if len(sent) != 2 {
		t.Errorf("%d were sent", len(sent))
	}
}
