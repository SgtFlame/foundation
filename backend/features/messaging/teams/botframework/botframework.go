// Package botframework is the small part of Microsoft's Bot Framework the
// Teams bot needs (forge 26j-3d), with no SDK: verifying the JWT Bot
// Framework sends with every activity to the messaging endpoint (the
// connection's hook), and the Connector API's token, conversations and
// activities for the bot's own posts.
//
// Verifying: the bearer token is RS256-signed by a key from the OpenID
// metadata's JWKS (kept a day, read again for a key id it lacks); its
// issuer is https://api.botframework.com, its audience the bot's app id,
// it has not expired (five minutes' leeway), and its serviceurl claim is
// the activity's serviceUrl.
package botframework

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/golang-jwt/jwt/v5"
)

// OpenIDURL is Bot Framework's OpenID metadata for the tokens it sends.
const OpenIDURL = "https://login.botframework.com/v1/.well-known/openidconfiguration"

// Issuer is the issuer of those tokens.
const Issuer = "https://api.botframework.com"

// TokenURL is where a bot gets its token, with %s the Microsoft Entra
// tenant (botframework.com for a multi-tenant bot).
const TokenURL = "https://login.microsoftonline.com/%s/oauth2/v2.0/token"

// Scope is the Connector API's scope.
const Scope = "https://api.botframework.com/.default"

// Leeway is the clock skew allowed.
const Leeway = 5 * time.Minute

// KeyAge is how long the keys are kept before they are read again.
const KeyAge = 24 * time.Hour

// Verifier checks the tokens Bot Framework sends.
type Verifier struct {
	OpenID string // OpenIDURL when empty
	HTTP   *http.Client
	Now    func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

func (v *Verifier) client() *http.Client {
	if v.HTTP != nil {
		return v.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// Verify checks an Authorization header for the bot appID and the
// activity's serviceURL.
func (v *Verifier) Verify(ctx context.Context, authorization, appID, serviceURL string) error {
	raw, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || raw == "" {
		return errors.New("no bearer token")
	}
	if appID == "" {
		return errors.New("the connection has no bot app id")
	}
	tok, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(Issuer), jwt.WithAudience(appID), jwt.WithLeeway(Leeway),
		jwt.WithTimeFunc(v.now), jwt.WithExpirationRequired())
	if err != nil {
		return err
	}
	claims, _ := tok.Claims.(jwt.MapClaims)
	su, _ := claims["serviceurl"].(string)
	if su == "" {
		su, _ = claims["serviceUrl"].(string)
	}
	if !sameURL(su, serviceURL) {
		return fmt.Errorf("the token is for service URL %q, the activity names %q", su, serviceURL)
	}
	return nil
}

func sameURL(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

// key is the signing key kid, reading the keys again when they are old
// or lack it.
func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	k, ok := v.keys[kid]
	fresh := v.now().Sub(v.fetched) < KeyAge
	v.mu.Unlock()
	if ok && fresh {
		return k, nil
	}
	keys, err := v.fetch(ctx)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.keys, v.fetched = keys, v.now()
	v.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("no signing key %q", kid)
}

func (v *Verifier) get(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	res, err := v.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", u, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	meta := v.OpenID
	if meta == "" {
		meta = OpenIDURL
	}
	var m struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := v.get(ctx, meta, &m); err != nil {
		return nil, fmt.Errorf("the OpenID metadata: %w", err)
	}
	var set JWKS
	if err := v.get(ctx, m.JWKS, &set); err != nil {
		return nil, fmt.Errorf("the signing keys: %w", err)
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return out, nil
}

// JWKS is a JSON Web Key Set.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// JWK is one RSA key.
type JWK struct {
	Kty          string   `json:"kty"`
	Use          string   `json:"use,omitempty"`
	Kid          string   `json:"kid"`
	N            string   `json:"n"`
	E            string   `json:"e"`
	Endorsements []string `json:"endorsements,omitempty"`
}

// KeyOf is an RSA public key as a JWK.
func KeyOf(kid string, k *rsa.PublicKey) JWK {
	return JWK{Kty: "RSA", Use: "sig", Kid: kid, N: base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
		E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()), Endorsements: []string{"msteams"}}
}

// Client is the bot's side of the Connector API.
type Client struct {
	AppID, Password string
	Tenant          string // botframework.com when empty
	TokenURL        string // TokenURL for Tenant when empty
	HTTP            *http.Client
	Now             func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// Token is the bot's access token, kept until five minutes before it
// ends.
func (c *Client) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && c.now().Before(c.expires) {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()
	if c.AppID == "" || c.Password == "" {
		return "", connectors.Errorf(connectors.CodeAuth, "the Teams bot needs its app id and password")
	}
	u := c.TokenURL
	if u == "" {
		tenant := c.Tenant
		if tenant == "" {
			tenant = "botframework.com"
		}
		u = fmt.Sprintf(TokenURL, url.PathEscape(tenant))
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.AppID}, "client_secret": {c.Password}, "scope": {Scope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return "", connectors.Errorf(connectors.CodeInvalid, "the bot's token: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.client().Do(req)
	if err != nil {
		return "", connectors.Errorf(connectors.CodeUnavailable, "the bot's token: Microsoft could not be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusUnauthorized {
			return "", connectors.Errorf(connectors.CodeAuth, "the bot's token was refused (%d): check its app id and password", res.StatusCode)
		}
		return "", refused("the bot's token", res, raw)
	}
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &t); err != nil || t.AccessToken == "" {
		return "", connectors.Errorf(connectors.CodeUnavailable, "the bot's token is not readable")
	}
	life := time.Duration(t.ExpiresIn) * time.Second
	if life <= 0 {
		life = time.Hour
	}
	c.mu.Lock()
	c.token, c.expires = t.AccessToken, c.now().Add(life-5*time.Minute)
	c.mu.Unlock()
	return t.AccessToken, nil
}

func refused(what string, res *http.Response, raw []byte) error {
	msg := what + ": Bot Framework answered " + strconv.Itoa(res.StatusCode)
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		msg += ": " + e.Error.Message
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return connectors.Errorf(connectors.CodeAuth, "%s", msg)
	case res.StatusCode == http.StatusNotFound:
		return connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case res.StatusCode == http.StatusTooManyRequests:
		ce := &connectors.Error{Code: connectors.CodeRateLimited, Message: msg, RetryAfterMs: 5000}
		if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
			ce.RetryAfterMs = int64(n) * 1000
		}
		return ce
	case res.StatusCode >= 500:
		return connectors.Errorf(connectors.CodeUnavailable, "%s", msg)
	}
	return connectors.Errorf(connectors.CodeInvalid, "%s", msg)
}

// call posts JSON to the Connector API at serviceURL.
func (c *Client) call(ctx context.Context, what, serviceURL, path string, body, out any) error {
	tok, err := c.Token(ctx)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(serviceURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%s: %v", what, err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client().Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "%s: Bot Framework could not be reached: %v", what, err)
	}
	defer res.Body.Close()
	ans, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode/100 != 2 {
		if res.StatusCode == http.StatusUnauthorized {
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
		}
		return refused(what, res, ans)
	}
	if out != nil && len(ans) > 0 {
		if err := json.Unmarshal(ans, out); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "%s: the answer is not readable: %v", what, err)
		}
	}
	return nil
}

// Send sends an activity into a conversation, giving its id.
func (c *Client) Send(ctx context.Context, serviceURL, conversation string, activity map[string]any) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.call(ctx, "sending the bot's message", serviceURL, "/v3/conversations/"+url.PathEscape(conversation)+"/activities", activity, &out)
	return out.ID, err
}

// Create makes a conversation (a one on one chat with a member, or a new
// thread in a channel), giving its id and the first activity's.
func (c *Client) Create(ctx context.Context, serviceURL string, params map[string]any) (string, string, error) {
	var out struct {
		ID         string `json:"id"`
		ActivityID string `json:"activityId"`
	}
	err := c.call(ctx, "making the bot's conversation", serviceURL, "/v3/conversations", params, &out)
	return out.ID, out.ActivityID, err
}
