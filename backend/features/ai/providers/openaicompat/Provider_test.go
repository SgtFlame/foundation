package openaicompat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/openaicompat/compattest"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
)

func TestContract(t *testing.T) {
	for _, flavor := range []Flavor{OpenAI, Azure, Local} {
		t.Run(string(flavor), func(t *testing.T) {
			srv := compattest.New()
			t.Cleanup(srv.Close)
			base := srv.URL + "/v1"
			if flavor == Azure {
				base = srv.URL + "/openai/deployments/{model}"
			}
			p := New(string(flavor), flavor, WithEndpoint(func(context.Context) Endpoint {
				return Endpoint{BaseURL: base, APIKey: "k", APIVersion: map[bool]string{true: "2024-10-21"}[flavor == Azure]}
			}))
			unconfigured := New(string(flavor), flavor)
			contracttest.Run(t, contracttest.Case{P: p, Stub: srv, Model: "gpt-4.1", Unconfigured: unconfigured, Busy: []int{429, 503}})
		})
	}
}

func TestAzureAddressing(t *testing.T) {
	srv := compattest.New()
	defer srv.Close()
	p := New("azure", Azure, WithEndpoint(func(context.Context) Endpoint {
		return Endpoint{BaseURL: srv.URL + "/openai/deployments/{model}", APIKey: "secret", APIVersion: "2024-10-21"}
	}))
	srv.Reply(contracttest.Reply{Text: "ok"})
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "my-gpt", Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	r, _ := srv.Last()
	if r.URL.Path != "/openai/deployments/my-gpt/chat/completions" || r.URL.Query().Get("api-version") != "2024-10-21" || r.Header.Get("api-key") != "secret" || r.Header.Get("Authorization") != "" {
		t.Fatalf("got %s %v", r.URL, r.Header)
	}
}

func TestLocalNeedsNoKey(t *testing.T) {
	srv := compattest.New()
	srv.NoKey = true
	defer srv.Close()
	p := New("local", Local, WithEndpoint(func(context.Context) Endpoint { return Endpoint{BaseURL: srv.URL + "/v1"} }))
	srv.Reply(contracttest.Reply{Text: "ok"})
	max := 100
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "llama3.3", MaxTokens: &max, Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	r, body := srv.Last()
	var b map[string]any
	_ = json.Unmarshal(body, &b)
	if r.Header.Get("Authorization") != "" || b["max_tokens"] != float64(100) || b["max_completion_tokens"] != nil {
		t.Fatalf("headers %v, body %v", r.Header, b)
	}
	if _, err := New("local", Local).Complete(context.Background(), chatservice.ChatInput{Model: "x", Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}}); err == nil {
		t.Fatal("a local provider without an address answered")
	}
}

func TestReasoningModels(t *testing.T) {
	srv := compattest.New()
	defer srv.Close()
	p := New("openai", OpenAI, WithEndpoint(func(context.Context) Endpoint { return Endpoint{BaseURL: srv.URL, APIKey: "k"} }))
	srv.Reply(contracttest.Reply{Text: "ok", Output: 10, Thinking: 30})
	temp, budget := float32(0.5), 0
	out, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "o4-mini", System: "be brief", Temperature: &temp, ThinkingBudget: &budget,
		Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, body := srv.Last()
	var b map[string]any
	_ = json.Unmarshal(body, &b)
	first := b["messages"].([]any)[0].(map[string]any)
	if b["temperature"] != nil || b["reasoning_effort"] != "low" || first["role"] != "developer" {
		t.Fatalf("body %v", b)
	}
	if out.Usage.OutputTokens != 10 || out.Usage.ThinkingTokens != 30 {
		t.Fatalf("usage %+v", out.Usage)
	}
}

func TestEmbed(t *testing.T) {
	srv := compattest.New()
	defer srv.Close()
	p := New("local", Local, WithEmbedModel("nomic-embed-text", 0), WithEndpoint(func(context.Context) Endpoint { return Endpoint{BaseURL: srv.URL, APIKey: "k"} }))
	out, err := p.Embed(context.Background(), embedservice.EmbedInput{Model: "nomic-embed-text", Texts: []string{"a", "bb", "ccc"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range out.Vectors {
		if v[(i+1)%8] != 1 {
			t.Fatalf("vector %d out of place: %v", i, v)
		}
	}
	if out.Usage.InputTokens != 3 {
		t.Fatalf("usage %+v", out.Usage)
	}
}
