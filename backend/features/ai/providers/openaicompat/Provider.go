// Package openaicompat is the provider for every server speaking OpenAI's
// Chat Completions and Embeddings APIs (forge 64f-1): OpenAI itself, Azure
// OpenAI with deployment names, and servers a firm runs, such as vLLM and
// Ollama, which is how a fine-tuned open model is used. One Provider is
// one endpoint; its Flavor says how that server is addressed.
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
)

// Flavor is how an endpoint is addressed and what it accepts.
type Flavor string

const (
	// OpenAI is api.openai.com: a bearer key, max_completion_tokens and
	// reasoning_effort for its reasoning models
	OpenAI Flavor = "openai"
	// Azure is an Azure OpenAI resource: the api-key header, an api-version
	// when given, and {model} in the base URL for a deployment's path
	Azure Flavor = "azure"
	// Local is any other compatible server (vLLM, Ollama, LM Studio): a
	// bearer key only when set, max_tokens
	Local Flavor = "local"
)

// DefaultOpenAIBaseURL is OpenAI's endpoint when an OpenAI flavor sets none.
const DefaultOpenAIBaseURL = "https://api.openai.com/v1"

// Endpoint is where a call goes and with which key.
type Endpoint struct {
	BaseURL    string
	APIKey     string
	APIVersion string // Azure's api-version, when the URL needs one
}

// Provider implements chatservice.Provider and embedservice.Provider.
type Provider struct {
	name       string // the catalog's provider ID, in errors and logs
	flavor     Flavor
	endpoint   func(ctx context.Context) Endpoint
	client     *http.Client
	chatModel  string
	embedModel string
	dimensions int
}

// Option configures the provider created by New.
type Option func(*Provider)

// WithEndpoint picks each call's address and key from its context.
func WithEndpoint(fn func(ctx context.Context) Endpoint) Option {
	return func(p *Provider) { p.endpoint = fn }
}

// WithHTTPClient replaces http.DefaultClient (tests, proxies).
func WithHTTPClient(c *http.Client) Option {
	return func(p *Provider) { p.client = c }
}

// WithChatModel is the model of calls that name none.
func WithChatModel(model string) Option {
	return func(p *Provider) { p.chatModel = model }
}

// WithEmbedModel sets the embedding model and the size asked of it (0
// for the model's own).
func WithEmbedModel(model string, dimensions int) Option {
	return func(p *Provider) { p.embedModel, p.dimensions = model, dimensions }
}

// New returns a provider named as the catalog names it (openai, azure,
// local) for an endpoint of flavor.
func New(name string, flavor Flavor, opts ...Option) *Provider {
	p := &Provider{name: name, flavor: flavor, client: http.DefaultClient, endpoint: func(context.Context) Endpoint { return Endpoint{} }}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

func (p *Provider) ChatModel() string { return p.chatModel }

func (p *Provider) EmbedModel() embedservice.ModelInfo {
	return embedservice.ModelInfo{Model: p.embedModel, Dimensions: p.dimensions, MaxBatch: 256}
}

func (p *Provider) Complete(ctx context.Context, in chatservice.ChatInput) (chatservice.ChatOutput, error) {
	body, err := p.chatRequest(in, false)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	resp, err := p.post(ctx, in.Model, "/chat/completions", body)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	defer resp.Body.Close()
	var c completion
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		return chatservice.ChatOutput{}, providers.FromTransport(p.name, err)
	}
	if len(c.Choices) == 0 {
		return chatservice.ChatOutput{}, providers.Errorf(http.StatusBadGateway, "%s: the reply has no choices", p.name)
	}
	ch := c.Choices[0]
	out := chatservice.ChatOutput{Content: ch.Message.Content, FinishReason: finishReason(ch.FinishReason), Usage: c.Usage.chat()}
	for _, tc := range ch.Message.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, tc.call())
	}
	return out, nil
}

func (p *Provider) Stream(ctx context.Context, in chatservice.ChatInput, onDelta func(chatservice.Delta) error) (chatservice.ChatOutput, error) {
	body, err := p.chatRequest(in, true)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	resp, err := p.post(ctx, in.Model, "/chat/completions", body)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	defer resp.Body.Close()
	var acc streamed
	err = providers.ReadSSE(resp.Body, func(_, data string) error {
		return acc.chunk(p.name, data, onDelta)
	})
	switch {
	case err == nil, errors.Is(err, errDone):
	case acc.deltaErr != nil:
		return chatservice.ChatOutput{}, acc.deltaErr
	case ctx.Err() != nil:
		return chatservice.ChatOutput{}, providers.FromTransport(p.name, ctx.Err())
	default:
		if pe, ok := errors.AsType[*providers.Error](err); ok {
			return chatservice.ChatOutput{}, pe
		}
		return chatservice.ChatOutput{}, providers.FromTransport(p.name, err)
	}
	return acc.output(), nil
}

func (p *Provider) Embed(ctx context.Context, in embedservice.EmbedInput) (embedservice.EmbedOutput, error) {
	req := map[string]any{"model": in.Model, "input": in.Texts}
	dims := in.Dimensions
	if dims == 0 {
		dims = p.dimensions
	}
	if dims > 0 {
		req["dimensions"] = dims
	}
	body, _ := json.Marshal(req)
	resp, err := p.post(ctx, in.Model, "/embeddings", body)
	if err != nil {
		return embedservice.EmbedOutput{}, err
	}
	defer resp.Body.Close()
	var r struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage usage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return embedservice.EmbedOutput{}, providers.FromTransport(p.name, err)
	}
	if len(r.Data) != len(in.Texts) {
		return embedservice.EmbedOutput{}, providers.Errorf(http.StatusBadGateway, "%s: %d embeddings for %d texts", p.name, len(r.Data), len(in.Texts))
	}
	out := embedservice.EmbedOutput{Vectors: make([][]float32, len(r.Data))}
	for i, d := range r.Data {
		at := d.Index
		if at < 0 || at >= len(out.Vectors) || out.Vectors[at] != nil {
			at = i
		}
		out.Vectors[at] = unit(d.Embedding)
	}
	out.Usage.InputTokens = r.Usage.PromptTokens
	return out, nil
}

// post sends a request to the endpoint and returns a 2xx response, or the
// server's error.
func (p *Provider) post(ctx context.Context, model, path string, body []byte) (*http.Response, error) {
	ep := p.endpoint(ctx)
	base := strings.TrimRight(ep.BaseURL, "/")
	if base == "" && p.flavor == OpenAI {
		base = DefaultOpenAIBaseURL
	}
	// A server the firm runs may need no key; the others do
	if base == "" || (ep.APIKey == "" && p.flavor != Local) {
		return nil, providers.ErrNotConfigured
	}
	target := strings.ReplaceAll(base, "{model}", url.PathEscape(model)) + path
	if ep.APIVersion != "" {
		target += "?api-version=" + url.QueryEscape(ep.APIVersion)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, providers.Errorf(http.StatusInternalServerError, "%s: %s", p.name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	switch {
	case p.flavor == Azure:
		req.Header.Set("api-key", ep.APIKey)
	case ep.APIKey != "":
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	start := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, providers.FromTransport(p.name, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		msg := errorMessage(raw)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		if providers.Debugging(ctx) {
			log.With("provider", p.name, "model", model, "elapsedMs", time.Since(start).Milliseconds(), "httpStatus", resp.StatusCode).
				Warn(ctx, "%s refused the request to %s: %d: %s", p.name, model, resp.StatusCode, msg)
		}
		return nil, providers.FromStatus(p.name, resp.StatusCode, msg)
	}
	return resp, nil
}

// errorMessage reads {"error": {"message"}} (OpenAI, Azure, vLLM) or
// {"error": "…"} (Ollama).
func errorMessage(raw []byte) string {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil || len(e.Error) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(e.Error, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(e.Error, &o)
	return o.Message
}

var log = providers.Log.Tags("openaicompat")

// unit scales v to length 1, as the stores' L2 search assumes; OpenAI's
// vectors already are, a firm's server's may not be.
func unit(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 || math.Abs(sum-1) < 1e-6 {
		return v
	}
	n := float32(math.Sqrt(sum))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x / n
	}
	return out
}
