// Package botsim is a pretend Bot Framework for the Teams bot's tests
// (forge 26j-3d), written from the Bot Connector and authentication
// references: the OpenID metadata and its signing keys, the token
// endpoint (client credentials for one app id and password), the
// Connector API's conversations and activities (each bot post kept), and
// activities sent to a messaging endpoint signed as Bot Framework signs
// them (RS256, issuer https://api.botframework.com, audience the app id,
// the serviceurl claim). Tokens can be minted expired, for another
// audience or with another key.
package botsim

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/messaging/teams/botframework"
	"github.com/golang-jwt/jwt/v5"
)

// The pretend bot.
const (
	AppID    = "b0700000-0000-4000-8000-0000000000b7"
	Password = "bot-secret"
	Kid      = "bf-key-1"
	BotID    = "28:" + AppID
)

// Posted is an activity the bot sent.
type Posted struct {
	ID           string
	Conversation string
	Activity     map[string]any
}

// Server is the pretend Bot Framework.
type Server struct {
	mu     sync.Mutex
	base   string
	key    *rsa.PrivateKey
	other  *rsa.PrivateKey
	tokens int
	next   int
	Posts  []Posted
	convs  map[string]map[string]any // conversations made, by id
	Now    func() time.Time
}

// New makes the server with its signing key (and another, unpublished).
func New() *Server {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	o, _ := rsa.GenerateKey(rand.Reader, 2048)
	return &Server{key: k, other: o, convs: map[string]map[string]any{}}
}

// SetBase sets the address the server is served at.
func (s *Server) SetBase(u string) { s.mu.Lock(); s.base = strings.TrimRight(u, "/"); s.mu.Unlock() }

// OpenID is the metadata URL; Token the token endpoint; ServiceURL the
// Connector API's.
func (s *Server) OpenID() string     { return s.base + "/openid" }
func (s *Server) Token() string      { return s.base + "/token" }
func (s *Server) ServiceURL() string { return s.base + "/smba/" }

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Tokens is how many tokens were issued.
func (s *Server) Tokens() int { s.mu.Lock(); defer s.mu.Unlock(); return s.tokens }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP answers /openid, /keys, /token and /smba/v3/conversations….
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/openid":
		writeJSON(w, 200, map[string]any{"issuer": botframework.Issuer, "jwks_uri": s.base + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	case r.URL.Path == "/keys":
		writeJSON(w, 200, botframework.JWKS{Keys: []botframework.JWK{botframework.KeyOf(Kid, &s.key.PublicKey)}})
	case r.URL.Path == "/token" && r.Method == http.MethodPost:
		_ = r.ParseForm()
		if r.Form.Get("client_id") != AppID || r.Form.Get("client_secret") != Password || r.Form.Get("scope") != botframework.Scope {
			writeJSON(w, 401, map[string]any{"error": "invalid_client"})
			return
		}
		s.mu.Lock()
		s.tokens++
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"token_type": "Bearer", "expires_in": 3600, "access_token": "bot-token"})
	case strings.HasPrefix(r.URL.Path, "/smba/v3/conversations"):
		if r.Header.Get("Authorization") != "Bearer bot-token" {
			writeJSON(w, 401, map[string]any{"error": map[string]any{"code": "Unauthorized", "message": "Authorization has been denied for this request."}})
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if json.Unmarshal(raw, &body) != nil {
			writeJSON(w, 400, map[string]any{"error": map[string]any{"code": "BadArgument", "message": "not JSON"}})
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/smba/v3/conversations")
		s.mu.Lock()
		defer s.mu.Unlock()
		if rest == "" {
			members, _ := body["members"].([]any)
			if len(members) == 0 {
				writeJSON(w, 400, map[string]any{"error": map[string]any{"code": "BadArgument", "message": "members are required"}})
				return
			}
			m, _ := members[0].(map[string]any)
			id, _ := m["id"].(string)
			if id == "" {
				writeJSON(w, 400, map[string]any{"error": map[string]any{"code": "BadArgument", "message": "a member needs its id"}})
				return
			}
			if strings.HasPrefix(id, "nobody") {
				writeJSON(w, 404, map[string]any{"error": map[string]any{"code": "NotFound", "message": "the user is not in the tenant"}})
				return
			}
			cid := "a:1on1-" + id
			s.convs[cid] = body
			writeJSON(w, 201, map[string]any{"id": cid})
			return
		}
		conv, ok := strings.CutSuffix(strings.TrimPrefix(rest, "/"), "/activities")
		if !ok || conv == "" {
			writeJSON(w, 404, map[string]any{"error": map[string]any{"code": "NotFound", "message": "no such route"}})
			return
		}
		s.next++
		id := fmt.Sprintf("17900000%05d", s.next)
		s.Posts = append(s.Posts, Posted{ID: id, Conversation: conv, Activity: body})
		writeJSON(w, 201, map[string]any{"id": id})
	default:
		http.NotFound(w, r)
	}
}

// Claims are a token's: Audience the app id, Expires its end, Other signs
// it with the unpublished key.
type Claims struct {
	Audience   string
	ServiceURL string
	Expires    time.Time
	Other      bool
}

// Sign mints a token as Bot Framework does.
func (s *Server) Sign(c Claims) string {
	if c.Audience == "" {
		c.Audience = AppID
	}
	if c.ServiceURL == "" {
		c.ServiceURL = s.ServiceURL()
	}
	if c.Expires.IsZero() {
		c.Expires = s.now().Add(time.Hour)
	}
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": botframework.Issuer, "aud": c.Audience, "serviceurl": c.ServiceURL,
		"nbf": s.now().Add(-time.Minute).Unix(), "exp": c.Expires.Unix()})
	t.Header["kid"] = Kid
	k := s.key
	if c.Other {
		k = s.other
	}
	out, _ := t.SignedString(k)
	return out
}

// Activity is an activity Teams sends the bot.
type Activity map[string]any

// Message is a channel message to the bot from user (an Entra object id,
// named name): in thread (its root's id) when given, mentioning the bot
// when mention is set.
func (s *Server) Message(id, channel, thread, user, name, text string, mention bool) Activity {
	conv := channel
	if thread != "" {
		conv += ";messageid=" + thread
	} else {
		conv += ";messageid=" + id
	}
	a := Activity{"type": "message", "id": id, "timestamp": s.now().UTC().Format(time.RFC3339Nano), "serviceUrl": s.ServiceURL(), "channelId": "msteams",
		"from":         map[string]any{"id": "29:" + user, "name": name, "aadObjectId": user},
		"recipient":    map[string]any{"id": BotID, "name": "Axiom"},
		"conversation": map[string]any{"id": conv, "conversationType": "channel", "isGroup": true, "tenantId": "f0000000-0000-4000-8000-0000000000f1"},
		"channelData":  map[string]any{"teamsChannelId": channel, "channel": map[string]any{"id": channel}, "tenant": map[string]any{"id": "f0000000-0000-4000-8000-0000000000f1"}},
		"textFormat":   "plain", "text": text}
	if mention {
		a["text"] = "<at>Axiom</at> " + text
		a["entities"] = []any{map[string]any{"type": "mention", "text": "<at>Axiom</at>", "mentioned": map[string]any{"id": BotID, "name": "Axiom"}}}
	}
	return a
}

// Submit is an Adaptive Card's Action.Submit pressed by user on the bot's
// card cardID (in thread, its root's id), carrying data.
func (s *Server) Submit(id, channel, thread, cardID, user string, data map[string]any) Activity {
	a := s.Message(id, channel, thread, user, "Dana", "", false)
	delete(a, "text")
	a["replyToId"] = cardID
	a["value"] = data
	return a
}

// Deliver posts an activity to the messaging endpoint with token (a
// valid one when empty), giving the status it answered.
func Deliver(hook, token string, a Activity) (int, error) {
	raw, _ := json.Marshal(a)
	req, err := http.NewRequest(http.MethodPost, hook, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}
