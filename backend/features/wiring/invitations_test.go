package wiring

import (
	"context"
	"testing"

	foundation "github.com/SgtFlame/foundation/backend/features"
)

// An install that lost an application to the tenant's seeding is tried
// again; one there already is done, and other refusals stand.
func TestInstallApp(t *testing.T) {
	ok := foundation.ServiceResponse{Code: 200}
	raced := foundation.ServiceResponse{Code: 409, ErrorCode: "install_failed"}
	there := foundation.ServiceResponse{Code: 409, ErrorCode: "app_installed"}
	denied := foundation.ServiceResponse{Code: 403, ErrorCode: "forbidden"}
	for name, c := range map[string]struct {
		answers []foundation.ServiceResponse
		want    string // the refusal's code, "" when it is installed
	}{
		"at once":        {[]foundation.ServiceResponse{ok}, ""},
		"there already":  {[]foundation.ServiceResponse{there}, ""},
		"after a race":   {[]foundation.ServiceResponse{raced, raced, ok}, ""},
		"never":          {[]foundation.ServiceResponse{raced, raced, raced, raced}, "install_failed"},
		"not allowed to": {[]foundation.ServiceResponse{denied}, "forbidden"},
	} {
		calls, got := 0, ""
		if f := installApp(context.Background(), 0, func() foundation.ServiceResponse { calls++; return c.answers[calls-1] }); f != nil {
			got = f.ErrorCode
		}
		if got != c.want || calls != len(c.answers) {
			t.Errorf("%s: refused with %q after %d installs", name, got, calls)
		}
	}
}
