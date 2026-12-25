// Package anthropic is the Anthropic Messages API provider for the chat
// service (forge 64f-1), on the HTTP API with the standard client.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// Defaults; each can be overridden with an Option.
const (
	DefaultBaseURL   = "https://api.anthropic.com"
	DefaultChatModel = "claude-sonnet-5-5"
	// Version is the anthropic-version header sent with every request
	Version = "2023-06-01"
	// defaultMaxTokens is max_tokens when a call sets none: the API needs
	// one, and a stream can afford more than a request that may time out
	defaultMaxTokens       = 16000
	defaultStreamMaxTokens = 32000
)

// Endpoint is where a call goes and with which key.
type Endpoint struct {
	APIKey  string
	BaseURL string // DefaultBaseURL when empty
}

// Provider implements chatservice.Provider.
type Provider struct {
	endpoint  func(ctx context.Context) Endpoint
	client    *http.Client
	chatModel string
}

// Option configures the provider created by New.
type Option func(*Provider)

// WithEndpoint picks each call's key and address from its context (whose
// principal features.CallFrom reads); an empty key fails the call as not
// configured.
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

// New returns a provider; without an endpoint every call fails as not configured.
func New(opts ...Option) *Provider {
	p := &Provider{client: http.DefaultClient, chatModel: DefaultChatModel, endpoint: func(context.Context) Endpoint { return Endpoint{} }}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

func (p *Provider) ChatModel() string { return p.chatModel }

func (p *Provider) Complete(ctx context.Context, in chatservice.ChatInput) (chatservice.ChatOutput, error) {
	resp, err := p.post(ctx, in, false)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	defer resp.Body.Close()
	var msg message
	if err := json.NewDecoder(resp.Body).Decode(&msg); err != nil {
		return chatservice.ChatOutput{}, providers.FromTransport("anthropic", err)
	}
	return msg.output(), nil
}

func (p *Provider) Stream(ctx context.Context, in chatservice.ChatInput, onDelta func(chatservice.Delta) error) (chatservice.ChatOutput, error) {
	resp, err := p.post(ctx, in, true)
	if err != nil {
		return chatservice.ChatOutput{}, err
	}
	defer resp.Body.Close()
	var acc streamed
	err = providers.ReadSSE(resp.Body, func(_, data string) error {
		return acc.event([]byte(data), onDelta)
	})
	switch {
	case err == nil:
	case acc.deltaErr != nil:
		return chatservice.ChatOutput{}, acc.deltaErr
	case ctx.Err() != nil:
		return chatservice.ChatOutput{}, providers.FromTransport("anthropic", ctx.Err())
	default:
		if pe, ok := errors.AsType[*providers.Error](err); ok {
			return chatservice.ChatOutput{}, pe
		}
		return chatservice.ChatOutput{}, providers.FromTransport("anthropic", err)
	}
	return acc.msg.output(), nil
}

// boundElsewhere is in the API's refusal of a thinking block when what came
// before it is not what it was when the block was made.
const boundElsewhere = "bound to a different conversation"

// post sends the request and returns a 2xx response, or the API's error. A
// request refused for its earlier thinking is sent once more without it:
// the model thinks again, which is better than no reply. Nothing should
// come to that, so it is logged.
func (p *Provider) post(ctx context.Context, in chatservice.ChatInput, stream bool) (*http.Response, error) {
	resp, err := p.send(ctx, in, stream, true)
	if pe, ok := errors.AsType[*providers.Error](err); ok && pe.Code == http.StatusBadRequest && strings.Contains(pe.Message, boundElsewhere) {
		log.With("model", in.Model).Warn(ctx, "%s refused its earlier thinking, so the request is sent again without it: %s", in.Model, pe.Message)
		return p.send(ctx, in, stream, false)
	}
	return resp, err
}

func (p *Provider) send(ctx context.Context, in chatservice.ChatInput, stream, keepThinking bool) (*http.Response, error) {
	ep := p.endpoint(ctx)
	if ep.APIKey == "" {
		return nil, providers.ErrNotConfigured
	}
	body, err := request(in, stream, keepThinking)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(ep.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, providers.Errorf(http.StatusInternalServerError, "anthropic: %s", err)
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", ep.APIKey)
	req.Header.Set("anthropic-version", Version)
	start := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, providers.FromTransport("anthropic", err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var e apiError
		_ = json.Unmarshal(raw, &e)
		msg := e.Error.Message
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		debugFailure(ctx, in.Model, start, resp.StatusCode, e.Error.Type, msg)
		return nil, providers.FromStatus("anthropic", resp.StatusCode, msg)
	}
	return resp, nil
}

type apiError struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

var log = providers.Log.Tags("anthropic")

// debugFailure logs the API's refusal when the call is debugged; prompts
// and replies are never logged.
func debugFailure(ctx context.Context, model string, start time.Time, status int, kind, msg string) {
	if !providers.Debugging(ctx) {
		return
	}
	log.With("model", model, "elapsedMs", time.Since(start).Milliseconds(), "httpStatus", status, "errorType", kind).
		Warn(ctx, "anthropic refused the request to %s: %d %s: %s", model, status, kind, msg)
}
