package route

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/ai/providers/anthropic"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/openaicompat"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/ai/settings"
)

// Settings reads the ai.providers section as a call's principal sees it
// (their own key, their tenant's, the server's).
type Settings func(ctx context.Context) aisettings.Providers

// Providers is the chat router serve uses: gemini (already made, with its
// own keys) as the default, Anthropic and the three Chat Completions
// endpoints reading their keys and addresses per call from settings, each
// passed through wrap (usage.ChatProvider, recording under its name).
func Providers(gemini chatservice.Provider, settings Settings, wrap func(p chatservice.Provider, name string) chatservice.Provider) Chat {
	if wrap == nil {
		wrap = func(p chatservice.Provider, _ string) chatservice.Provider { return p }
	}
	compat := func(id string, flavor openaicompat.Flavor) chatservice.Provider {
		return wrap(openaicompat.New(id, flavor, openaicompat.WithEndpoint(func(ctx context.Context) openaicompat.Endpoint {
			e := settings(ctx).Endpoint(id)
			return openaicompat.Endpoint{BaseURL: e.BaseURL, APIKey: e.APIKey, APIVersion: e.APIVersion}
		})), id)
	}
	return Chat{Default: aisettings.ProviderGemini, By: map[string]chatservice.Provider{
		aisettings.ProviderGemini: wrap(gemini, aisettings.ProviderGemini),
		aisettings.ProviderAnthropic: wrap(anthropic.New(anthropic.WithEndpoint(func(ctx context.Context) anthropic.Endpoint {
			e := settings(ctx).Anthropic
			return anthropic.Endpoint{APIKey: e.APIKey, BaseURL: e.BaseURL}
		})), aisettings.ProviderAnthropic),
		aisettings.ProviderOpenAI: compat(aisettings.ProviderOpenAI, openaicompat.OpenAI),
		aisettings.ProviderAzure:  compat(aisettings.ProviderAzure, openaicompat.Azure),
		aisettings.ProviderLocal:  compat(aisettings.ProviderLocal, openaicompat.Local),
	}}
}
