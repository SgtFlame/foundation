package route

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/anthropic/anthropictest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/gemini"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/gemini/geminitest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/openaicompat/compattest"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	chatimpl "github.com/SgtFlame/foundation/backend/features/ai/services/chatservice/impl"
	"github.com/SgtFlame/foundation/backend/features/ai/settings"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/usage"
)

// sections is a config.Reader over fixed section values.
type sections map[string]string

func (s sections) Resolved(_ features.ServiceArgs, section string) (json.RawMessage, error) {
	return json.RawMessage(s[section]), nil
}

const catalog = `{"models": [
	{"id": "flash", "provider": "gemini", "model": "gemini-3.8-flash", "kind": "chat", "pricing": {"currency": "USD", "inputPerMTok": 1, "outputPerMTok": 1}},
	{"id": "sonnet", "provider": "anthropic", "model": "claude-sonnet-5-5", "kind": "chat", "pricing": {"currency": "USD", "inputPerMTok": 2, "cachedInputPerMTok": 0.1, "outputPerMTok": 10}},
	{"id": "llama", "provider": "local", "model": "llama3.3", "kind": "chat", "pricing": {"currency": "USD", "inputPerMTok": 0, "outputPerMTok": 0}}]}`

// Each call goes to the provider the catalog names for its model, with
// that provider's settings, and its usage is priced from the catalog
// under that provider.
func TestCallsFollowTheCatalog(t *testing.T) {
	g, a, l := geminitest.New(), anthropictest.New(), compattest.New()
	defer g.Close()
	defer a.Close()
	defer l.Close()
	l.NoKey = true
	for _, s := range []contracttest.Stub{g, a, l} {
		s.Reply(contracttest.Reply{Text: "ok", Input: 1000, Cached: 200, Output: 100})
	}

	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, usage.Models()...); err != nil {
		t.Fatal(err)
	}
	cfg := sections{
		aisettings.ModelsID: catalog,
		aisettings.LevelsID: `{"levels": [{"id": "standard", "modelRef": "flash", "default": true}, {"id": "deep", "modelRef": "sonnet"}]}`,
	}
	rec := usage.NewRecorder(usage.StoreIn(gdb), func(context.Context) (aisettings.Models, error) {
		var m aisettings.Models
		return m, json.Unmarshal([]byte(catalog), &m)
	}, nil, nil)

	settings := func(context.Context) aisettings.Providers {
		var p aisettings.Providers
		p.Anthropic = aisettings.Endpoint{APIKey: "a-key", BaseURL: a.URL}
		p.Local = aisettings.Endpoint{BaseURL: l.URL + "/v1"}
		return p
	}
	router := Providers(gemini.New(gemini.WithAPIKey("g-key"), gemini.WithBaseURL(g.URL)), settings,
		func(p chatservice.Provider, name string) chatservice.Provider {
			return usage.ChatProvider(p, name, rec)
		})
	s := chatimpl.New(chatimpl.WithProvider(router), chatimpl.WithConfig(cfg))
	args := features.ServiceArgs{Principal: features.LocalPrincipal()}
	msgs := []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}

	for name, call := range map[string]struct {
		args chatservice.CompleteArgs
		stub interface{ Requests() int }
	}{
		"default level": {chatservice.CompleteArgs{ServiceArgs: args, Level: "standard", Messages: msgs}, g},
		"deep level":    {chatservice.CompleteArgs{ServiceArgs: args, Level: "deep", Messages: msgs}, a},
		"model ref":     {chatservice.CompleteArgs{ServiceArgs: args, ModelRef: "llama", Messages: msgs}, l},
		"model by id":   {chatservice.CompleteArgs{ServiceArgs: args, Model: "claude-sonnet-5-5", Messages: msgs}, a},
	} {
		before := call.stub.Requests()
		resp := s.Complete(call.args)
		if resp.Common.Code != http.StatusOK || resp.Message.Content != "ok" {
			t.Fatalf("%s: %+v", name, resp)
		}
		if call.stub.Requests() != before+1 {
			t.Errorf("%s: the call did not reach its provider", name)
		}
	}
	rec.Close()

	var recs []usage.Record
	if err := gdb.Order("id").Find(&recs).Error; err != nil {
		t.Fatal(err)
	}
	byProvider := map[string]int64{}
	for _, r := range recs {
		byProvider[r.Provider+"/"+r.ModelName] += r.CostMicros
	}
	if len(recs) != 4 || byProvider["anthropic/claude-sonnet-5-5"] != 2*(800*2+200*0.1+100*10) || byProvider["gemini/gemini-3.8-flash"] != 1100 {
		t.Fatalf("records %v", byProvider)
	}

	// A provider the router does not know fails as a bad request
	if _, err := router.Complete(context.Background(), chatservice.ChatInput{Provider: "nowhere", Model: "x", Messages: msgs}); err == nil {
		t.Fatal("an unknown provider answered")
	}
}
