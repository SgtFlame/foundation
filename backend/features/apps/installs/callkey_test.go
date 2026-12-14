package installs

import (
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
)

// The callKey input is the caller's (forge 62e-2): never in the schema a
// model sees.
func TestInputSchemaHidesCallKey(t *testing.T) {
	s := string(InputSchema([]cognition.Pin{{ID: "body", Type: "string", Description: "The email"}, {ID: CallKeyInput, Type: "string", Optional: true}}))
	if strings.Contains(s, CallKeyInput) || !strings.Contains(s, `"body"`) {
		t.Fatalf("schema: %s", s)
	}
}
