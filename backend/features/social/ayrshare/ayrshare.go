// Package ayrshare is the social.ayrshare connector type (forge 66d-2b):
// social.publishing@1 on a LinkedIn company page or personal profile
// through Ayrshare's social media API, a paid service that holds the
// LinkedIn sign-in (LinkedIn gives its own page posting API only to
// approved partners).
//
// A connection is one Ayrshare profile's LinkedIn account: settings
// network (linkedin), profileKey (the client's Ayrshare User Profile key;
// the account's Primary Profile when empty) and apiKey, the Ayrshare
// account's API key, a secret.
//
//   - account.check: GET /api/user, the linked LinkedIn account.
//   - post.create: each image is uploaded (POST /api/media/upload, a
//     base64 data URI), then POST /api/post with the image addresses,
//     their descriptions as linkedInOptions.altText and the key as
//     idempotencyKey, so Ayrshare refuses a second post under one key
//     however often a publish is retried. The connector ledger answers a
//     key already published across processes, the session its own; a key
//     Ayrshare refuses as used that neither knows is a conflict.
//   - post.delete: DELETE /api/post by Ayrshare's post id, which is the
//     post's id here (analytics and delete take it, not LinkedIn's).
//   - post.metrics: POST /api/analytics/post per post: likes, comments,
//     shares (reposts), impressions and clicks.
//   - account.insights: POST /api/analytics/social gives LinkedIn's
//     lifetime totals only, so today's followers, as Bluesky and Mastodon.
package ayrshare

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
)

// TypeID is the connector type.
const TypeID = "social.ayrshare"

// LinkedIn is the network a connection publishes to.
const LinkedIn = "linkedin"

// LinkedIn's limits through Ayrshare.
const (
	MaxLength     = 3000
	MaxImages     = 9
	MaxImageBytes = 5 << 20
)

// SettingsSchema is social.ayrshare's settings.
const SettingsSchema = `{"type":"object","properties":{
  "network":{"type":"string","title":"Network","enum":["linkedin"],"default":"linkedin","description":"The network the Ayrshare profile publishes to: linkedin, a company page or a personal profile, whichever is linked to the profile"},
  "profileKey":{"type":"string","title":"Profile key","description":"The Ayrshare User Profile's key, one profile per client; the Ayrshare account's Primary Profile when empty"},
  "apiKey":{"type":"secret","title":"API key","description":"The Ayrshare account's API key, from the Ayrshare dashboard's API Key page"}},
  "required":["network","apiKey"]}`

// Type is social.ayrshare.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{social.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		Meta: connectors.Meta{Title: "LinkedIn (through Ayrshare)", Description: "A LinkedIn company page or personal profile linked to an Ayrshare profile, with the Ayrshare account's API key: implements social.publishing@1, publishing posts of up to 3,000 characters with up to 9 images and their descriptions, once however often a publish is retried, deleting them, reading back their likes, comments, shares, impressions and clicks, and the account's followers.", Tags: []string{"social", "publishing", "linkedin", "ayrshare"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	Network    string `json:"network"`
	ProfileKey string `json:"profileKey"`
	APIKey     string `json:"apiKey"`
}

// Options are for tests: API the service's address
// (https://api.ayrshare.com when empty), HTTP the client, Now the clock.
type Options struct {
	API  string
	HTTP *http.Client
	Now  func() time.Time
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/") + "/api"
	}
	return "https://api.ayrshare.com/api"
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
	if st.Network == "" {
		st.Network = LinkedIn
	}
	if st.Network != LinkedIn {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's network is linkedin, not %q", st.Network)
	}
	if st.APIKey == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection has no Ayrshare API key").NotRetryable()
	}
	hc := &http.Client{Timeout: 90 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, st: st, hc: hc, keys: map[string]social.Post{}}, nil
}

// Session is one connection's Ayrshare profile.
type Session struct {
	o  Options
	st Settings
	hc *http.Client

	mu        sync.Mutex
	account   *social.Account
	keys      map[string]social.Post
	publishMu sync.Mutex
}

func (x *Session) Close() error { return nil }

// apiError is one of Ayrshare's error answers, at the top level or in
// errors.
type apiError struct {
	Code     int    `json:"code"`
	Message  string `json:"message"`
	Platform string `json:"platform"`
}

// failure maps an Ayrshare refusal to the contract's error.
func failure(status int, retryAfter string, raw []byte) *connectors.Error {
	var e struct {
		apiError
		Errors []apiError `json:"errors"`
	}
	_ = json.Unmarshal(raw, &e)
	first := e.apiError
	if first.Message == "" && len(e.Errors) > 0 {
		first = e.Errors[0]
	}
	msg := first.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "idempotency") || strings.Contains(lower, "idempotent"):
		return connectors.Errorf(connectors.CodeConflict, "Ayrshare already has a post under this key: %s", msg).NotRetryable()
	case strings.Contains(lower, "not linked") || strings.Contains(lower, "be linked") || strings.Contains(lower, "re-link") || strings.Contains(lower, "relink"):
		return connectors.Errorf(connectors.CodeAuth, "LinkedIn is not linked to the Ayrshare profile: %s", msg).NotRetryable()
	case first.Code == 114 || first.Code == 383 || status == http.StatusNotFound:
		return connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return connectors.Errorf(connectors.CodeAuth, "Ayrshare refused the API key or profile: %s", msg).NotRetryable()
	}
	return social.StatusError(status, retryAfter, "Ayrshare: "+msg)
}

// call makes one JSON request. A refusal is a *connectors.Error.
func (x *Session) call(method, path string, body any, into any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return connectors.Errorf(connectors.CodeInvalid, "%v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, x.o.base()+path, rd)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+x.st.APIKey)
	if x.st.ProfileKey != "" {
		req.Header.Set("Profile-Key", x.st.ProfileKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Ayrshare cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return failure(res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	var st struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &st) == nil && st.Status == "error" {
		return failure(http.StatusBadRequest, "", raw)
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Ayrshare's answer cannot be read: %v", err)
		}
	}
	return nil
}

// theAccount finds the LinkedIn account linked to the profile, once per
// session.
func (x *Session) theAccount() (*social.Account, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.account != nil {
		return x.account, nil
	}
	var res struct {
		DisplayNames []struct {
			Platform        string `json:"platform"`
			DisplayName     string `json:"displayName"`
			Username        string `json:"username"`
			ProfileURL      string `json:"profileUrl"`
			RefreshRequired any    `json:"refreshRequired"`
		} `json:"displayNames"`
	}
	if err := x.call(http.MethodGet, "/user", nil, &res); err != nil {
		return nil, err
	}
	for _, d := range res.DisplayNames {
		if d.Platform != x.st.Network {
			continue
		}
		handle := d.Username
		if handle == "" {
			handle = d.DisplayName
		}
		x.account = &social.Account{Network: LinkedIn, Handle: handle, Name: d.DisplayName, URL: d.ProfileURL, MaxLength: MaxLength, MaxImages: MaxImages}
		return x.account, nil
	}
	return nil, connectors.Errorf(connectors.CodeAuth, "no LinkedIn account is linked to the Ayrshare profile; link one in Ayrshare's social accounts page").NotRetryable()
}

// Call runs one social.publishing operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if op == "account.insights" {
		days, err := social.InsightRange(args)
		if err != nil {
			return nil, err
		}
		if _, err := x.theAccount(); err != nil {
			return nil, err
		}
		n, err := x.followers()
		if err != nil {
			return nil, err
		}
		return json.Marshal(social.FollowersToday(days, x.o.now(), n))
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
	a, err := x.theAccount()
	if err != nil {
		return nil, err
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "account.check":
		return json.Marshal(a)
	case "post.create":
		return x.create(in.Key, in.Text, in.Images)
	case "post.delete":
		if in.ID == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.delete needs an id")
		}
		err := x.call(http.MethodDelete, "/post", map[string]string{"id": in.ID}, nil)
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			return json.RawMessage(`{"deleted":false}`), nil
		}
		if err != nil {
			return nil, err
		}
		return json.RawMessage(`{"deleted":true}`), nil
	case "post.metrics":
		if len(in.IDs) == 0 || len(in.IDs) > social.MaxMetricsIDs {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.metrics takes 1 to %d ids, not %d", social.MaxMetricsIDs, len(in.IDs))
		}
		return x.metrics(in.IDs)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "social.ayrshare has no operation %s", op)
}

// upload puts an image in Ayrshare's media store: its address.
func (x *Session) upload(im social.Image) (string, error) {
	var res struct {
		URL string `json:"url"`
	}
	body := map[string]string{"file": "data:" + im.ContentType + ";base64," + im.Data, "fileName": im.Name}
	if im.Alt != "" {
		body["description"] = im.Alt
	}
	if err := x.call(http.MethodPost, "/media/upload", body, &res); err != nil {
		return "", err
	}
	if res.URL == "" {
		return "", connectors.Errorf(connectors.CodeUnavailable, "Ayrshare gave no address for image %s", im.Name)
	}
	return res.URL, nil
}

func (x *Session) create(key, text string, images []social.Image) (json.RawMessage, error) {
	if key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs a key")
	}
	x.publishMu.Lock()
	defer x.publishMu.Unlock()
	if p, ok := x.keys[key]; ok {
		return json.Marshal(p)
	}
	if l := social.Length(text); l > MaxLength {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the text is %d characters; LinkedIn takes at most %d", l, MaxLength)
	}
	if _, err := social.CheckImages(images, MaxImages, MaxImageBytes, base64.StdEncoding.DecodeString); err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a LinkedIn post needs text")
	}
	var urls, alts []string
	var posted []social.PostedImage
	for _, im := range images {
		u, err := x.upload(im)
		if err != nil {
			return nil, err
		}
		urls, alts = append(urls, u), append(alts, im.Alt)
		posted = append(posted, social.PostedImage{URL: u, Alt: im.Alt})
	}
	body := map[string]any{"post": text, "platforms": []string{x.st.Network}, "idempotencyKey": key}
	if len(urls) > 0 {
		body["mediaUrls"] = urls
		body["linkedInOptions"] = map[string]any{"altText": alts}
	}
	var res struct {
		ID      string `json:"id"`
		PostIDs []struct {
			Status   string `json:"status"`
			ID       string `json:"id"`
			PostURL  string `json:"postUrl"`
			Platform string `json:"platform"`
		} `json:"postIds"`
	}
	if err := x.call(http.MethodPost, "/post", body, &res); err != nil {
		return nil, err
	}
	if res.ID == "" {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "Ayrshare gave no post id")
	}
	post := social.Post{ID: res.ID, Key: key, Text: text, Images: posted, Posted: x.o.now().Format(time.RFC3339)}
	for _, p := range res.PostIDs {
		if p.Platform == x.st.Network {
			post.URL = p.PostURL
		}
	}
	if post.URL == "" {
		post.URL = "https://www.linkedin.com/feed/"
	}
	x.keys[key] = post
	return json.Marshal(post)
}

func (x *Session) metrics(ids []string) (json.RawMessage, error) {
	out := struct {
		Metrics []social.Metrics `json:"metrics"`
		Missing []string         `json:"missing,omitempty"`
	}{Metrics: []social.Metrics{}}
	at := x.o.now().Format(time.RFC3339)
	for _, id := range ids {
		var res map[string]json.RawMessage
		err := x.call(http.MethodPost, "/analytics/post", map[string]any{"id": id, "platforms": []string{x.st.Network}}, &res)
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			out.Missing = append(out.Missing, id)
			continue
		}
		if err != nil {
			return nil, err
		}
		var net struct {
			Analytics struct {
				Likes       *int `json:"likeCount"`
				Comments    *int `json:"commentCount"`
				Shares      *int `json:"shareCount"`
				Impressions *int `json:"impressionCount"`
				Clicks      *int `json:"clickCount"`
			} `json:"analytics"`
		}
		_ = json.Unmarshal(res[x.st.Network], &net)
		a := net.Analytics
		m := social.Metrics{ID: id, At: at, Likes: a.Likes, Replies: a.Comments, Reposts: a.Shares, Impressions: a.Impressions, Clicks: a.Clicks}
		out.Metrics = append(out.Metrics, m)
	}
	return json.Marshal(out)
}

// followers reads the account's follower count now: a company page's
// totalFollowerCount, a personal profile's followersCount.
func (x *Session) followers() (int, error) {
	var res map[string]json.RawMessage
	if err := x.call(http.MethodPost, "/analytics/social", map[string]any{"platforms": []string{x.st.Network}}, &res); err != nil {
		return 0, err
	}
	var net struct {
		Analytics struct {
			Followers *struct {
				Total int `json:"totalFollowerCount"`
			} `json:"followers"`
			FollowersCount *int `json:"followersCount"`
		} `json:"analytics"`
	}
	_ = json.Unmarshal(res[x.st.Network], &net)
	switch {
	case net.Analytics.Followers != nil:
		return net.Analytics.Followers.Total, nil
	case net.Analytics.FollowersCount != nil:
		return *net.Analytics.FollowersCount, nil
	}
	return 0, nil
}
