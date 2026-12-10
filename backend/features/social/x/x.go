// Package x is the social.x connector type (forge 62h-3b):
// social.publishing@1 on an X account, through the X API v2, signed in
// with X (the x OAuth provider: OAuth 2.0 with PKCE, offline.access for a
// refresh token). X charges for its API by use, so each tenant signs in
// through an X app of its own and pays X for what it posts and reads.
//
//   - account.check: /2/users/me, the person's @username.
//   - post.create: images go up through /2/media/upload (category
//     tweet_image), their descriptions through /2/media/metadata, then
//     POST /2/tweets with their media ids. A text is at most 280 by X's
//     weighting (a link is 23, most characters outside Latin scripts 2).
//     X keeps no idempotency key: the connector ledger answers a key
//     already published, and the session remembers its own.
//   - post.delete: DELETE /2/tweets/<id>.
//   - post.metrics: /2/tweets?ids= with public_metrics (likes, reposts,
//     replies, quotes, impressions) and, for the account's own posts of
//     the last 30 days, non_public_metrics (link clicks); asked again
//     with public_metrics alone when X refuses those.
//   - account.insights: followers today (/2/users/me public_metrics).
package x

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
	"github.com/SgtFlame/foundation/backend/features/social"
)

// TypeID is the connector type.
const TypeID = "social.x"

// Limits of a post.
const (
	MaxLength     = 280
	MaxImages     = 4
	MaxImageBytes = 5 << 20
	MaxAltLength  = 1000
)

// Scopes social.x asks for.
var Scopes = []string{"tweet.read", "tweet.write", "users.read", "media.write", "offline.access"}

// SettingsSchema is social.x's settings: none but the sign-in.
const SettingsSchema = `{"type":"object","properties":{}}`

// Type is social.x.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{social.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		OAuth: &connectors.OAuth{Provider: oauthproviders.X, Scopes: Scopes},
		Meta:  connectors.Meta{Title: "X", Description: "An X account, signed in with X through the tenant's own X app (X charges the app for its use of the API): implements social.publishing@1, publishing posts of up to 280 weighted characters with up to 4 images, deleting them, reading likes, reposts, replies, quotes, impressions and link clicks, and the account's followers today.", Tags: []string{"social", "publishing", "x", "twitter"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	AccessToken string `json:"accessToken"`
}

// Options are for tests: API the API's address (https://api.x.com when
// empty), HTTP the client, Now the clock.
type Options struct {
	API  string
	HTTP *http.Client
	Now  func() time.Time
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/")
	}
	return "https://api.x.com"
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		return Open(conn, o)
	}}
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	if st.AccessToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with X").NotRetryable()
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, st: st, hc: hc, keys: map[string]social.Post{}}, nil
}

// Session is one connection's account.
type Session struct {
	o  Options
	st Settings
	hc *http.Client

	mu        sync.Mutex
	me        *user
	keys      map[string]social.Post
	publishMu sync.Mutex
}

type user struct{ ID, Name, Username string }

func (c *Session) Close() error { return nil }

// apiError maps an X API error to the contract's: v2 problems
// ({title, detail, type, status}) and the older {errors: [{message,
// code}]}.
func apiError(status int, h http.Header, raw []byte) *connectors.Error {
	var e struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Type   string `json:"type"`
		Errors []struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Detail
	if msg == "" && len(e.Errors) > 0 {
		msg = e.Errors[0].Message
	}
	if msg == "" {
		msg = e.Title
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	switch {
	case status == http.StatusUnauthorized:
		return connectors.Errorf(connectors.CodeAuth, "X refused the sign-in; sign in again: %s", msg).NotRetryable()
	case status == http.StatusPaymentRequired:
		return connectors.Errorf(connectors.CodeRateLimited, "the tenant's X app has no API credits left; add credits in X's developer console: %s", msg).NotRetryable()
	case status == http.StatusForbidden && strings.Contains(strings.ToLower(msg), "duplicate"):
		return connectors.Errorf(connectors.CodeInvalid, "X refuses a post identical to a recent one: %s", msg)
	case status == http.StatusForbidden:
		return connectors.Errorf(connectors.CodeAuth, "X refused the permission: %s", msg).NotRetryable()
	case status == http.StatusTooManyRequests:
		ce := connectors.Errorf(connectors.CodeRateLimited, "X asks to slow down: %s", msg)
		if reset, err := strconv.ParseInt(h.Get("X-Rate-Limit-Reset"), 10, 64); err == nil {
			ce.RetryAfterMs = max(time.Until(time.Unix(reset, 0)).Milliseconds(), 1000)
		}
		return ce
	}
	return social.StatusError(status, h.Get("Retry-After"), "X: "+msg)
}

// do makes one request with the connection's token.
func (c *Session) do(method, path string, body io.Reader, contentType string, into any) error {
	req, err := http.NewRequest(method, c.o.base()+path, body)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.st.AccessToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "X cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return apiError(res.StatusCode, res.Header, raw)
	}
	if into != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, into); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "X's answer cannot be read: %v", err)
		}
	}
	return nil
}

func (c *Session) doJSON(method, path string, v, into any) error {
	b, _ := json.Marshal(v)
	return c.do(method, path, bytes.NewReader(b), "application/json", into)
}

type meAnswer struct {
	Data struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Username string `json:"username"`
		Metrics  struct {
			Followers int `json:"followers_count"`
		} `json:"public_metrics"`
	} `json:"data"`
}

func (c *Session) readMe() (meAnswer, error) {
	var a meAnswer
	if err := c.do(http.MethodGet, "/2/users/me?user.fields=public_metrics", nil, "", &a); err != nil {
		return a, err
	}
	if a.Data.ID == "" {
		return a, connectors.Errorf(connectors.CodeAuth, "X did not say who signed in").NotRetryable()
	}
	return a, nil
}

// theUser reads who signed in, once per session.
func (c *Session) theUser() (*user, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.me != nil {
		return c.me, nil
	}
	a, err := c.readMe()
	if err != nil {
		return nil, err
	}
	c.me = &user{ID: a.Data.ID, Name: a.Data.Name, Username: a.Data.Username}
	return c.me, nil
}

// Call runs one social.publishing operation.
func (c *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if op == "account.insights" {
		days, err := social.InsightRange(args)
		if err != nil {
			return nil, err
		}
		a, err := c.readMe()
		if err != nil {
			return nil, err
		}
		return json.Marshal(social.FollowersToday(days, c.o.now(), a.Data.Metrics.Followers))
	}
	var in struct {
		Key    string         `json:"key"`
		Text   string         `json:"text"`
		Images []social.Image `json:"images"`
		ID     string         `json:"id"`
		IDs    []string       `json:"ids"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
	}
	me, err := c.theUser()
	if err != nil {
		return nil, err
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "account.check":
		return json.Marshal(social.Account{Network: "x", Handle: "@" + me.Username, Name: me.Name, URL: "https://x.com/" + me.Username, MaxLength: MaxLength, MaxImages: MaxImages})
	case "post.create":
		return c.create(me, in.Key, in.Text, in.Images)
	case "post.delete":
		if in.ID == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.delete needs an id")
		}
		var res struct {
			Data struct {
				Deleted bool `json:"deleted"`
			} `json:"data"`
		}
		err := c.do(http.MethodDelete, "/2/tweets/"+url.PathEscape(in.ID), nil, "", &res)
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			return json.RawMessage(`{"deleted":false}`), nil
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"deleted": res.Data.Deleted})
	case "post.metrics":
		if len(in.IDs) == 0 || len(in.IDs) > social.MaxMetricsIDs {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.metrics takes 1 to %d ids, not %d", social.MaxMetricsIDs, len(in.IDs))
		}
		return c.metrics(in.IDs)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "social.x has no operation %s", op)
}

// upload sends one image and its description: its media id.
func (c *Session) upload(im social.Image, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("media_category", "tweet_image")
	_ = mw.WriteField("media_type", im.ContentType)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="media"; filename=%q`, im.Name))
	h.Set("Content-Type", im.ContentType)
	w, _ := mw.CreatePart(h)
	_, _ = w.Write(data)
	_ = mw.Close()
	var res struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.do(http.MethodPost, "/2/media/upload", &buf, mw.FormDataContentType(), &res); err != nil {
		return "", err
	}
	if res.Data.ID == "" {
		return "", connectors.Errorf(connectors.CodeUnavailable, "X gave no media id")
	}
	if im.Alt != "" {
		if err := c.doJSON(http.MethodPost, "/2/media/metadata", map[string]any{"id": res.Data.ID, "metadata": map[string]any{"alt_text": map[string]any{"text": im.Alt}}}, nil); err != nil {
			return "", err
		}
	}
	return res.Data.ID, nil
}

func (c *Session) create(me *user, key, text string, images []social.Image) (json.RawMessage, error) {
	if key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs a key")
	}
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	if p, ok := c.keys[key]; ok {
		return json.Marshal(p)
	}
	if l := Weighted(text); l > MaxLength {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the text counts %d by X's weighting; X takes at most %d", l, MaxLength)
	}
	data, err := social.CheckImages(images, MaxImages, MaxImageBytes, base64.StdEncoding.DecodeString)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs text or an image")
	}
	for i, im := range images {
		if social.Length(im.Alt) > MaxAltLength {
			return nil, connectors.Errorf(connectors.CodeInvalid, "image %d's description is longer than %d characters", i+1, MaxAltLength)
		}
	}
	var ids []string
	var posted []social.PostedImage
	for i, im := range images {
		id, err := c.upload(im, data[i])
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		posted = append(posted, social.PostedImage{Alt: im.Alt})
	}
	body := map[string]any{"text": text}
	if len(ids) > 0 {
		body["media"] = map[string]any{"media_ids": ids}
	}
	var res struct {
		Data struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"data"`
	}
	if err := c.doJSON(http.MethodPost, "/2/tweets", body, &res); err != nil {
		return nil, err
	}
	if res.Data.ID == "" {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "X published the post but gave no id")
	}
	post := social.Post{ID: res.Data.ID, URL: "https://x.com/" + me.Username + "/status/" + res.Data.ID, Key: key, Text: text, Images: posted, Posted: c.o.now().Format(time.RFC3339)}
	c.keys[key] = post
	return json.Marshal(post)
}

type tweetsAnswer struct {
	Data []struct {
		ID     string `json:"id"`
		Public *struct {
			Retweets    int `json:"retweet_count"`
			Replies     int `json:"reply_count"`
			Likes       int `json:"like_count"`
			Quotes      int `json:"quote_count"`
			Impressions int `json:"impression_count"`
		} `json:"public_metrics"`
		NonPublic *struct {
			Impressions int `json:"impression_count"`
			LinkClicks  int `json:"url_link_clicks"`
		} `json:"non_public_metrics"`
	} `json:"data"`
	Errors []struct {
		Value      string `json:"value"`
		ResourceID string `json:"resource_id"`
		Type       string `json:"type"`
	} `json:"errors"`
}

func intp(n int) *int { return &n }

func (c *Session) metrics(ids []string) (json.RawMessage, error) {
	q := "/2/tweets?ids=" + url.QueryEscape(strings.Join(ids, ","))
	var a tweetsAnswer
	err := c.do(http.MethodGet, q+"&tweet.fields=public_metrics,non_public_metrics", nil, "", &a)
	if ce, ok := err.(*connectors.Error); ok && (ce.Code == connectors.CodeInvalid || (ce.Code == connectors.CodeAuth && strings.HasPrefix(ce.Message, "X refused the permission"))) {
		a = tweetsAnswer{}
		err = c.do(http.MethodGet, q+"&tweet.fields=public_metrics", nil, "", &a)
	}
	if err != nil {
		return nil, err
	}
	out := struct {
		Metrics []social.Metrics `json:"metrics"`
		Missing []string         `json:"missing,omitempty"`
	}{Metrics: []social.Metrics{}}
	at := c.o.now().Format(time.RFC3339)
	found := map[string]bool{}
	for _, t := range a.Data {
		found[t.ID] = true
		m := social.Metrics{ID: t.ID, At: at}
		if p := t.Public; p != nil {
			m.Likes, m.Reposts, m.Replies, m.Quotes, m.Impressions = intp(p.Likes), intp(p.Retweets), intp(p.Replies), intp(p.Quotes), intp(p.Impressions)
		}
		if n := t.NonPublic; n != nil {
			m.Clicks = intp(n.LinkClicks)
			if n.Impressions > 0 {
				m.Impressions = intp(n.Impressions)
			}
		}
		out.Metrics = append(out.Metrics, m)
	}
	for _, id := range ids {
		if !found[id] {
			out.Missing = append(out.Missing, id)
		}
	}
	return json.Marshal(out)
}

var link = regexp.MustCompile(`https?://[^\s]+`)

// Weighted is a text's length as X counts it: a link 23, a character in
// the ranges X weighs 1 (Latin and common punctuation) 1, any other
// (CJK, emoji) 2.
func Weighted(s string) int {
	n := 0
	s = link.ReplaceAllStringFunc(s, func(string) string { n += 23; return "" })
	for _, r := range s {
		switch {
		case r <= 4351, r >= 8192 && r <= 8205, r >= 8208 && r <= 8223, r >= 8242 && r <= 8247:
			n++
		default:
			n += 2
		}
	}
	return n
}
