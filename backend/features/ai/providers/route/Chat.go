// Package route sends each chat call to the provider the model catalog
// names for its model (forge 64f-1), so one chat service speaks to Gemini,
// Anthropic and every Chat Completions endpoint at once.
package route

import (
	"context"
	"net/http"

	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// Chat is a chatservice.Provider over providers by catalog ID; a call
// naming no provider goes to Default's.
type Chat struct {
	Default string
	By      map[string]chatservice.Provider
}

func (c Chat) pick(id string) (chatservice.Provider, error) {
	if id == "" {
		id = c.Default
	}
	p, ok := c.By[id]
	if !ok || p == nil {
		return nil, providers.Errorf(http.StatusBadRequest, "there is no AI provider %q", id)
	}
	return p, nil
}

// ChatModel is the default provider's default model.
func (c Chat) ChatModel() string {
	if p, err := c.pick(""); err == nil {
		return p.ChatModel()
	}
	return ""
}

func (c Chat) Complete(ctx context.Context, in chatservice.ChatInput) (chatservice.ChatOutput, error) {
	p, err := c.pick(in.Provider)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	return p.Complete(ctx, in)
}

func (c Chat) Stream(ctx context.Context, in chatservice.ChatInput, onDelta func(chatservice.Delta) error) (chatservice.ChatOutput, error) {
	p, err := c.pick(in.Provider)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	return p.Stream(ctx, in, onDelta)
}
