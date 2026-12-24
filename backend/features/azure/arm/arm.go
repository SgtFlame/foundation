// Package arm is the client of the Azure Resource Manager REST API every
// Azure connector type shares (forge 23k-2, from infra.azure's): signed in
// as a service principal with its client secret (OAuth2 client
// credentials), the token kept until it nearly expires.
package arm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/infra/providers"
)

// The service roots.
const (
	Login      = "https://login.microsoftonline.com"
	Management = "https://management.azure.com"
)

// Account is the service principal that signs in, and its subscription.
type Account struct {
	TenantID       string `json:"tenantId"`
	ClientID       string `json:"clientId"`
	ClientSecret   string `json:"clientSecret"`
	SubscriptionID string `json:"subscriptionId"`
}

// Options are for tests: Login and Management replace the service roots
// and HTTP the client.
type Options struct {
	Login, Management string
	HTTP              *http.Client
}

// Client calls Azure Resource Manager as one account.
type Client struct {
	a Account
	o Options
	c providers.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// New makes a client; an account missing a part is invalid.
func New(a Account, o Options) (*Client, error) {
	for _, f := range []struct{ name, v string }{{"tenantId", a.TenantID}, {"clientId", a.ClientID}, {"clientSecret", a.ClientSecret}, {"subscriptionId", a.SubscriptionID}} {
		if f.v == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%s is required", f.name)
		}
	}
	if o.Login == "" {
		o.Login = Login
	}
	if o.Management == "" {
		o.Management = Management
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: providers.DefaultTimeout}
	}
	c := &Client{a: a, o: o}
	c.c = providers.Client{Base: o.Management, HTTP: o.HTTP, Message: message, Auth: c.Authorize}
	return c, nil
}

func message(body []byte) string {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Code    string `json:"code"` // Azure DNS leaves the envelope out of some errors
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Error.Code == "" && e.Error.Message == "" {
		e.Error.Code, e.Error.Message = e.Code, e.Message
	}
	if e.Error.Code != "" {
		return e.Error.Code + ": " + e.Error.Message
	}
	return e.Error.Message
}

func loginMessage(body []byte) string {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Error == "" {
		return ""
	}
	first, _, _ := strings.Cut(e.Description, "\r\n")
	return e.Error + ": " + first
}

// Authorize sets the token SignIn got on a request.
func (c *Client) Authorize(r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.Header.Set("Authorization", "Bearer "+c.token)
}

// SignIn gets a token unless the cached one lasts another minute.
func (c *Client) SignIn(ctx context.Context) error {
	c.mu.Lock()
	ok := c.token != "" && time.Now().Add(time.Minute).Before(c.expires)
	c.mu.Unlock()
	if ok {
		return nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.a.ClientID}, "client_secret": {c.a.ClientSecret}, "scope": {Management + "/.default"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.o.Login, "/")+"/"+url.PathEscape(c.a.TenantID)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "the tenant id is not valid")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.o.HTTP.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Microsoft Entra cannot be reached")
	}
	defer res.Body.Close()
	var t struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	var raw json.RawMessage
	_ = json.NewDecoder(res.Body).Decode(&raw)
	if code := providers.Status(res.StatusCode); code != "" {
		if res.StatusCode == http.StatusBadRequest {
			code = connectors.CodeAuth // a wrong secret or client is 400 invalid_client
		}
		return connectors.Errorf(code, "signing in to Microsoft Entra: %d %s", res.StatusCode, loginMessage(raw))
	}
	_ = json.Unmarshal(raw, &t)
	secs, _ := strconv.Atoi(strings.Trim(string(t.ExpiresIn), `"`))
	if t.AccessToken == "" {
		return connectors.Errorf(connectors.CodeAuth, "Microsoft Entra gave no token")
	}
	c.mu.Lock()
	c.token, c.expires = t.AccessToken, time.Now().Add(time.Duration(secs)*time.Second)
	c.mu.Unlock()
	return nil
}

// Do signs in and sends one request with its API version.
func (c *Client) Do(ctx context.Context, method, path, version string, q url.Values, body, out any) (http.Header, error) {
	return c.DoWith(ctx, method, path, version, q, nil, body, out)
}

// DoWith is Do with more headers, such as If-Match.
func (c *Client) DoWith(ctx context.Context, method, path, version string, q url.Values, header map[string]string, body, out any) (http.Header, error) {
	if err := c.SignIn(ctx); err != nil {
		return nil, err
	}
	if q == nil {
		q = url.Values{}
	}
	q.Set("api-version", version)
	pc := c.c
	pc.Auth = func(r *http.Request) {
		c.Authorize(r)
		for k, v := range header {
			r.Header.Set(k, v)
		}
	}
	return pc.Do(ctx, method, path, q, body, out)
}

// Raw sends a request to a full path and query Azure gave (an operation's
// address), signed in.
func (c *Client) Raw(ctx context.Context, method, path string, q url.Values, body, out any) (http.Header, error) {
	if err := c.SignIn(ctx); err != nil {
		return nil, err
	}
	return c.c.Do(ctx, method, path, q, body, out)
}

// HTTP is the client's transport, for an address answered by its status
// alone.
func (c *Client) HTTP() *http.Client { return c.o.HTTP }

// Base is the management root.
func (c *Client) Base() string { return strings.TrimRight(c.o.Management, "/") }

// Subscription is the subscription's path.
func (c *Client) Subscription() string {
	return "/subscriptions/" + url.PathEscape(c.a.SubscriptionID)
}
