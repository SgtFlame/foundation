package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

var mailTestLog = logging.In("identity").Tags("mail")

// mailTest is identity.mail.test's result: the message was handed to the
// mail server, or why it was not.
type mailTest struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// mailTestCall sends a test through the deployment's mail sender (forge
// 23k-1), for whoever may change that setting. The words are fixed, so the
// call cannot be used to write to people.
func mailTestCall(send func(context.Context, guest.Message) error) live.Call {
	return live.Call{
		Descriptor: extensions.Descriptor{ID: "identity.mail.test", Source: "identity"}, Title: "Test the deployment's mail sender",
		Description: "Sends a test mail with fixed words to one address through the deployment's mail sender (the identity.mail setting). Args {to}; ends with one result event {ok, error}. Needs config.write on that setting.",
		Run: func(c live.CallRun) *foundation.ServiceResponse {
			const action, resource = "config.write", "app/config:" + guest.MailSectionID
			if err := authz.Check(c.Context(), c.Principal, action, resource).Err(action, resource); err != nil {
				return c.Fail(authz.Status, err)
			}
			var a struct{ To string }
			_ = json.Unmarshal(c.Args, &a)
			if to, err := mail.ParseAddress(a.To); err != nil || to.Address != a.To {
				return c.Fail(http.StatusBadRequest, mailTestLog.Code("invalid_args").Errorf("identity.mail.test needs the address to send to"))
			}
			res := mailTest{OK: true}
			if err := send(c.Context(), guest.Message{To: a.To, Subject: "Axiom can send mail",
				Body: "This is a test. Axiom sends sign-in codes and invitations from this address.\n"}); err != nil {
				res = mailTest{Error: err.Error()}
				var ce *connectors.Error
				if errors.As(err, &ce) {
					res.Error = ce.Message
				}
			}
			c.Emit("result", res)
			return nil
		},
	}
}
