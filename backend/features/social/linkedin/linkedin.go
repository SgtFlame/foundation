// Package linkedin is the social.linkedin connector type (forge 62h-3a):
// social.publishing@1 on a person's own LinkedIn profile, through
// LinkedIn's Posts API, signed in with LinkedIn (the linkedin OAuth
// provider: OpenID Connect plus w_member_social, the "Share on LinkedIn"
// product any app may add).
//
// LinkedIn gives posting as a company page (w_organization_social) and
// every count (r_member_social, r_organization_social) only to apps it
// approves for its Community Management API, which must then be the
// app's only product; company pages are read through Ayrshare
// (social.ayrshare), and posting as a page waits for an approved app of
// its own (plans/062h-3-LinkedIn.md).
//
//   - account.check: /v2/userinfo, the person (urn:li:person:<sub>).
//   - post.create: images go up through /rest/images?action=initializeUpload
//     and a PUT of the bytes; one image is content.media, two to 20
//     content.multiImage. The text is LinkedIn's "little text": reserved
//     characters are escaped and #word becomes a hashtag. The Posts API
//     keeps no idempotency key: the connector ledger answers a key already
//     published, and the session remembers its own.
//   - post.delete: DELETE /rest/posts/<urn>; a post already gone is
//     deleted: false.
//   - post.metrics: reading a member's post needs r_member_social, so a
//     post's counts are left out (nil); a post LinkedIn says is gone, or
//     this session deleted, is missing.
//   - account.insights: none (every count unsupported).
//
// LinkedIn's access tokens last 60 days and ordinary apps get no refresh
// token: the connection asks to be signed in again when one expires.
package linkedin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
	"github.com/SgtFlame/foundation/backend/features/social"
)

// TypeID is the connector type.
const TypeID = "social.linkedin"

// Version is the LinkedIn-Version header the type speaks (YYYYMM; each
// version is served for a year).
const Version = "202611"

// Limits of a member's post.
const (
	MaxLength     = 3000
	MaxImages     = 20
	MaxImageBytes = 8 << 20
)

// Scopes social.linkedin asks for.
var Scopes = []string{"openid", "profile", "w_member_social"}

// SettingsSchema is social.linkedin's settings: none but the sign-in.
const SettingsSchema = `{"type":"object","properties":{}}`

// Type is social.linkedin.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{social.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		OAuth: &connectors.OAuth{Provider: oauthproviders.LinkedIn, Scopes: Scopes},
		Meta:  connectors.Meta{Title: "LinkedIn profile", Description: "A person's own LinkedIn profile, signed in with LinkedIn: implements social.publishing@1, publishing posts of up to 3,000 characters with up to 20 images and deleting them. LinkedIn gives no counts to ordinary apps, so post.metrics leaves them out and account.insights has none; company pages are read through Ayrshare.", Tags: []string{"social", "publishing", "linkedin"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	AccessToken string `json:"accessToken"`
}

// Options are for tests: API the API's address (https://api.linkedin.com
// when empty), HTTP the client, Now the clock.
type Options struct {
	API  string
	HTTP *http.Client
	Now  func() time.Time
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/")
	}
	return "https://api.linkedin.com"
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
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with LinkedIn").NotRetryable()
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, st: st, hc: hc, keys: map[string]social.Post{}, deleted: map[string]bool{}}, nil
}

// Session is one connection's profile.
type Session struct {
	o  Options
	st Settings
	hc *http.Client

	mu        sync.Mutex
	me        *member
	keys      map[string]social.Post
	deleted   map[string]bool
	publishMu sync.Mutex
}

type member struct{ URN, Name string }

func (x *Session) Close() error { return nil }

// apiError maps a LinkedIn error ({status, serviceErrorCode, code,
// message}) to the contract's.
func apiError(status int, retryAfter string, raw []byte) *connectors.Error {
	var e struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	switch status {
	case http.StatusUnauthorized:
		return connectors.Errorf(connectors.CodeAuth, "LinkedIn refused the sign-in (%s); sign in again: %s", e.Code, msg).NotRetryable()
	case http.StatusForbidden:
		return connectors.Errorf(connectors.CodeAuth, "LinkedIn refused the permission: %s", msg).NotRetryable()
	}
	return social.StatusError(status, retryAfter, "LinkedIn: "+msg)
}

// do makes one request with the connection's token. A refusal is a
// *connectors.Error; the answer's headers come back for x-restli-id.
func (x *Session) do(method, u string, body io.Reader, contentType string, rest bool, into any) (http.Header, error) {
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+x.st.AccessToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if rest {
		req.Header.Set("LinkedIn-Version", Version)
		req.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "LinkedIn cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return nil, apiError(res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	if into != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, into); err != nil {
			return nil, connectors.Errorf(connectors.CodeUnavailable, "LinkedIn's answer cannot be read: %v", err)
		}
	}
	return res.Header, nil
}

func (x *Session) restJSON(method, path string, v any, into any) (http.Header, error) {
	var body io.Reader
	ct := ""
	if v != nil {
		b, _ := json.Marshal(v)
		body, ct = bytes.NewReader(b), "application/json"
	}
	return x.do(method, x.o.base()+path, body, ct, true, into)
}

// theMember reads who signed in, once per session.
func (x *Session) theMember() (*member, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.me != nil {
		return x.me, nil
	}
	var u struct {
		Sub  string `json:"sub"`
		Name string `json:"name"`
	}
	if _, err := x.do(http.MethodGet, x.o.base()+"/v2/userinfo", nil, "", false, &u); err != nil {
		return nil, err
	}
	if u.Sub == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "LinkedIn did not say who signed in").NotRetryable()
	}
	x.me = &member{URN: "urn:li:person:" + u.Sub, Name: u.Name}
	return x.me, nil
}

// Call runs one social.publishing operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if op == "account.insights" {
		if _, err := social.InsightRange(args); err != nil {
			return nil, err
		}
		return json.Marshal(social.Insights{Days: []social.InsightDay{}, Unsupported: social.InsightFields})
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
	me, err := x.theMember()
	if err != nil {
		return nil, err
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "account.check":
		return json.Marshal(social.Account{Network: "linkedin", Handle: me.Name, Name: me.Name, URL: "https://www.linkedin.com/in/me/", MaxLength: MaxLength, MaxImages: MaxImages})
	case "post.create":
		return x.create(me, in.Key, in.Text, in.Images)
	case "post.delete":
		if in.ID == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.delete needs an id")
		}
		x.mu.Lock()
		gone := x.deleted[in.ID]
		x.mu.Unlock()
		if gone {
			return json.RawMessage(`{"deleted":false}`), nil
		}
		_, err := x.restJSON(http.MethodDelete, "/rest/posts/"+url.PathEscape(in.ID), nil, nil)
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			return json.RawMessage(`{"deleted":false}`), nil
		}
		if err != nil {
			return nil, err
		}
		x.mu.Lock()
		x.deleted[in.ID] = true
		x.mu.Unlock()
		return json.RawMessage(`{"deleted":true}`), nil
	case "post.metrics":
		if len(in.IDs) == 0 || len(in.IDs) > social.MaxMetricsIDs {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.metrics takes 1 to %d ids, not %d", social.MaxMetricsIDs, len(in.IDs))
		}
		return x.metrics(in.IDs)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "social.linkedin has no operation %s", op)
}

// image uploads one image: its urn:li:image.
func (x *Session) image(me *member, im social.Image, data []byte) (string, error) {
	var init struct {
		Value struct {
			UploadURL string `json:"uploadUrl"`
			Image     string `json:"image"`
		} `json:"value"`
	}
	if _, err := x.restJSON(http.MethodPost, "/rest/images?action=initializeUpload", map[string]any{"initializeUploadRequest": map[string]any{"owner": me.URN}}, &init); err != nil {
		return "", err
	}
	if init.Value.UploadURL == "" || init.Value.Image == "" {
		return "", connectors.Errorf(connectors.CodeUnavailable, "LinkedIn gave no upload address")
	}
	if _, err := x.do(http.MethodPut, init.Value.UploadURL, bytes.NewReader(data), im.ContentType, false, nil); err != nil {
		return "", err
	}
	return init.Value.Image, nil
}

func (x *Session) create(me *member, key, text string, images []social.Image) (json.RawMessage, error) {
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
	data, err := social.CheckImages(images, MaxImages, MaxImageBytes, base64.StdEncoding.DecodeString)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs text or an image")
	}
	for _, im := range images {
		if im.ContentType == "image/webp" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "LinkedIn takes JPEG, PNG or GIF images, not WebP")
		}
	}
	var urns []string
	var posted []social.PostedImage
	for i, im := range images {
		urn, err := x.image(me, im, data[i])
		if err != nil {
			return nil, err
		}
		urns = append(urns, urn)
		posted = append(posted, social.PostedImage{URL: urn, Alt: im.Alt})
	}
	body := map[string]any{
		"author":                    me.URN,
		"commentary":                LittleText(text),
		"visibility":                "PUBLIC",
		"distribution":              map[string]any{"feedDistribution": "MAIN_FEED", "targetEntities": []any{}, "thirdPartyDistributionChannels": []any{}},
		"lifecycleState":            "PUBLISHED",
		"isReshareDisabledByAuthor": false,
	}
	switch len(urns) {
	case 0:
	case 1:
		body["content"] = map[string]any{"media": map[string]any{"id": urns[0], "altText": images[0].Alt}}
	default:
		var list []any
		for i, u := range urns {
			list = append(list, map[string]any{"id": u, "altText": images[i].Alt})
		}
		body["content"] = map[string]any{"multiImage": map[string]any{"images": list}}
	}
	h, err := x.restJSON(http.MethodPost, "/rest/posts", body, nil)
	if err != nil {
		return nil, err
	}
	id := h.Get("X-Restli-Id")
	if id == "" {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "LinkedIn published the post but gave no id")
	}
	post := social.Post{ID: id, URL: "https://www.linkedin.com/feed/update/" + id + "/", Key: key, Text: text, Images: posted, Posted: x.o.now().Format(time.RFC3339)}
	x.keys[key] = post
	return json.Marshal(post)
}

// metrics: LinkedIn gives a member's counts only with r_member_social,
// so each post is asked for (403 leaves its counts out, 404 is missing).
func (x *Session) metrics(ids []string) (json.RawMessage, error) {
	out := struct {
		Metrics []social.Metrics `json:"metrics"`
		Missing []string         `json:"missing,omitempty"`
	}{Metrics: []social.Metrics{}}
	at := x.o.now().Format(time.RFC3339)
	for _, id := range ids {
		x.mu.Lock()
		gone := x.deleted[id]
		x.mu.Unlock()
		if gone {
			out.Missing = append(out.Missing, id)
			continue
		}
		_, err := x.restJSON(http.MethodGet, "/rest/posts/"+url.PathEscape(id), nil, nil)
		if ce, ok := err.(*connectors.Error); ok {
			switch {
			case ce.Code == connectors.CodeNotFound:
				out.Missing = append(out.Missing, id)
				continue
			case ce.Code == connectors.CodeAuth && strings.HasPrefix(ce.Message, "LinkedIn refused the permission"):
				err = nil // no r_member_social: the post is there as far as we know
			}
		}
		if err != nil {
			return nil, err
		}
		out.Metrics = append(out.Metrics, social.Metrics{ID: id, At: at})
	}
	return json.Marshal(out)
}

var hashtag = regexp.MustCompile(`(^|[^\p{L}\p{N}_])#([\p{L}\p{N}_]+)`)

// LittleText is text in LinkedIn's "little text" format: its reserved
// characters | { } @ [ ] ( ) < > # \ * _ ~ escaped with a backslash (an
// unescaped one may cut the post short), and each #word a hashtag
// ({hashtag|\#|word}).
func LittleText(s string) string {
	var tags []string
	s = strings.ReplaceAll(s, "\x00", "")
	s = hashtag.ReplaceAllStringFunc(s, func(m string) string {
		sub := hashtag.FindStringSubmatch(m)
		tags = append(tags, sub[2])
		return sub[1] + "\x00"
	})
	var b strings.Builder
	t := 0
	for _, r := range s {
		switch r {
		case 0:
			b.WriteString(`{hashtag|\#|` + escape(tags[t]) + `}`)
			t++
			continue
		case '|', '{', '}', '@', '[', ']', '(', ')', '<', '>', '#', '\\', '*', '_', '~':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`|{}@[]()<>#\*_~`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
