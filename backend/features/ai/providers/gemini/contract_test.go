package gemini

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/gemini/geminitest"
)

func TestContract(t *testing.T) {
	srv := geminitest.New()
	defer srv.Close()
	t.Setenv("GEMINI_API_KEY", "")
	p := New(WithAPIKey("k"), WithBaseURL(srv.URL))
	contracttest.Run(t, contracttest.Case{P: p, Stub: srv, Model: "gemini-3.8-flash", Unconfigured: New(WithBaseURL(srv.URL)), Busy: []int{429, 503}, ByName: true})
}
