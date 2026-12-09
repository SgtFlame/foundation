// Package meta is the social.meta connector type (forge 66d-2):
// social.publishing@1 on a Facebook Page or the Instagram professional
// account linked to it, through Meta's Graph API, signed in with
// Facebook Login (the meta OAuth provider: a long-lived person's token,
// from which the Page's own token, which does not expire, is read).
//
// A connection is one network: settings network facebook or instagram,
// and page, the Page's id (the first Page the person manages when left
// empty).
//
//   - account.check: the Page (/me/accounts) and its Instagram account.
//   - post.create: Facebook: images go up as unpublished Page photos, then
//     a feed post attaches them; text alone is a feed post. Instagram
//     takes no post without an image: each image goes up as an
//     unpublished Page photo for an address Instagram fetches, then one
//     media container (or a carousel of up to 10) is published once
//     ready. The Graph API keeps no idempotency key: the connector
//     ledger answers a key already published, and the session remembers
//     its own.
//   - post.delete: Facebook deletes; Instagram's API cannot delete media
//     (notSupported).
//   - post.metrics: Facebook reactions, comments, shares and the post's
//     impressions and clicks; Instagram likes, comments, shares and views.
//   - account.insights: Facebook page_follows, page_impressions_unique
//     (reach), page_impressions, page_post_engagements, page_views_total;
//     Instagram follower_count, reach and profile_views (no impressions or
//     engagements per day).
package meta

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
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
	"github.com/SgtFlame/foundation/backend/features/social"
)

// TypeID is the connector type.
const TypeID = "social.meta"

// The networks a connection publishes to.
const (
	Facebook  = "facebook"
	Instagram = "instagram"
)

// Limits of each network.
const (
	FacebookMaxLength  = 63206
	InstagramMaxLength = 2200
	MaxImages          = 10
	MaxImageBytes      = 8 << 20
)

// Scopes social.meta asks for.
var Scopes = []string{"pages_show_list", "pages_read_engagement", "pages_manage_posts", "read_insights", "business_management", "instagram_basic", "instagram_content_publish", "instagram_manage_insights"}

// SettingsSchema is social.meta's settings.
const SettingsSchema = `{"type":"object","properties":{
  "network":{"type":"string","title":"Network","enum":["facebook","instagram"],"description":"Publish to the Facebook Page, or to the Instagram professional account linked to it"},
  "page":{"type":"string","title":"Page id","description":"The Facebook Page's id; the first Page the person who signs in manages when left empty"}},
  "required":["network"]}`

// Type is social.meta.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{social.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		OAuth: &connectors.OAuth{Provider: oauthproviders.Meta, Scopes: Scopes},
		Meta:  connectors.Meta{Title: "Facebook and Instagram", Description: "A Facebook Page, or the Instagram professional account linked to it, signed in with Facebook: implements social.publishing@1, publishing Page posts with up to 10 images and Instagram images and carousels (Instagram takes no post without an image), deleting Page posts, reading reactions, comments, shares, impressions and views, and the account's followers, reach and engagement per day.", Tags: []string{"social", "publishing", "facebook", "instagram", "meta"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	Network     string `json:"network"`
	Page        string `json:"page"`
	AccessToken string `json:"accessToken"`
}

// Options are for tests: Graph the API's address (https://graph.facebook.com
// when empty), HTTP the client, Now the clock, Poll how long to wait
// between asks for an Instagram container still processing.
type Options struct {
	Graph string
	HTTP  *http.Client
	Now   func() time.Time
	Poll  time.Duration
}

func (o Options) base() string {
	if o.Graph != "" {
		return strings.TrimRight(o.Graph, "/") + "/" + oauthproviders.MetaGraph
	}
	return "https://graph.facebook.com/" + oauthproviders.MetaGraph
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func (o Options) poll() time.Duration {
	if o.Poll > 0 {
		return o.Poll
	}
	return 2 * time.Second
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
	if st.Network != Facebook && st.Network != Instagram {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's network is facebook or instagram, not %q", st.Network)
	}
	if st.AccessToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with Facebook").NotRetryable()
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, st: st, hc: hc, keys: map[string]social.Post{}}, nil
}

// Session is one connection's Page or Instagram account.
type Session struct {
	o  Options
	st Settings
	hc *http.Client

	mu        sync.Mutex
	page      *page
	keys      map[string]social.Post
	publishMu sync.Mutex
}

type page struct {
	ID, Name, Token, Link string
	IG, IGUser, IGName    string
}

func (x *Session) Close() error { return nil }

// graphError maps a Graph API error to the contract's.
func graphError(status int, raw []byte) *connectors.Error {
	var e struct {
		Error struct {
			Message     string `json:"message"`
			Code        int    `json:"code"`
			Subcode     int    `json:"error_subcode"`
			UserMsg     string `json:"error_user_msg"`
			IsTransient bool   `json:"is_transient"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Error.Message
	if e.Error.UserMsg != "" {
		msg = e.Error.UserMsg
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	switch c := e.Error.Code; {
	case c == 190 || c == 102:
		return connectors.Errorf(connectors.CodeAuth, "Facebook refused the sign-in: %s", msg).NotRetryable()
	case c == 10 || (c >= 200 && c < 300):
		return connectors.Errorf(connectors.CodeAuth, "Facebook refused the permission: %s", msg).NotRetryable()
	case c == 4 || c == 17 || c == 32 || c == 613 || (c >= 80000 && c < 80100):
		return connectors.Errorf(connectors.CodeRateLimited, "Facebook asks to slow down: %s", msg)
	case c == 100 && e.Error.Subcode == 33, status == http.StatusNotFound:
		return connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case c == 1 || c == 2 || e.Error.IsTransient || status >= 500:
		return connectors.Errorf(connectors.CodeUnavailable, "Facebook failed: %s", msg)
	case c != 0 || status == http.StatusBadRequest:
		return connectors.Errorf(connectors.CodeInvalid, "Facebook refused it: %s", msg)
	}
	return social.StatusError(status, "", msg)
}

// call makes one Graph API request with the token given: query for GET
// and DELETE, a form or a multipart body for POST. A refusal is a
// *connectors.Error.
func (x *Session) call(method, path, token string, params url.Values, body io.Reader, contentType string, into any) error {
	if params == nil {
		params = url.Values{}
	}
	u := x.o.base() + path
	var rd io.Reader
	switch {
	case body != nil:
		params.Set("access_token", token)
		u += "?" + params.Encode()
		rd = body
	case method == http.MethodPost:
		params.Set("access_token", token)
		rd, contentType = strings.NewReader(params.Encode()), "application/x-www-form-urlencoded"
	default:
		params.Set("access_token", token)
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Facebook cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return graphError(res.StatusCode, raw)
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Facebook's answer cannot be read: %v", err)
		}
	}
	return nil
}

// thePage finds the connection's Page, its token and its Instagram
// account, once per session.
func (x *Session) thePage() (*page, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.page != nil {
		return x.page, nil
	}
	var res struct {
		Data []struct {
			ID, Name, Link string
			AccessToken    string                               `json:"access_token"`
			IG             *struct{ ID, Username, Name string } `json:"instagram_business_account"`
		}
	}
	if err := x.call(http.MethodGet, "/me/accounts", x.st.AccessToken, url.Values{"fields": {"id,name,link,access_token,instagram_business_account{id,username,name}"}, "limit": {"100"}}, nil, "", &res); err != nil {
		return nil, err
	}
	for _, p := range res.Data {
		if x.st.Page != "" && p.ID != x.st.Page {
			continue
		}
		pg := &page{ID: p.ID, Name: p.Name, Token: p.AccessToken, Link: p.Link}
		if pg.Link == "" {
			pg.Link = "https://www.facebook.com/" + p.ID
		}
		if p.IG != nil {
			pg.IG, pg.IGUser, pg.IGName = p.IG.ID, p.IG.Username, p.IG.Name
		}
		if x.st.Network == Instagram && pg.IG == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the Page %s has no Instagram professional account linked to it", p.Name).NotRetryable()
		}
		x.page = pg
		return pg, nil
	}
	if x.st.Page != "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the person who signed in does not manage the Page %s", x.st.Page).NotRetryable()
	}
	return nil, connectors.Errorf(connectors.CodeAuth, "the person who signed in manages no Facebook Page").NotRetryable()
}

func (x *Session) maxLength() int {
	if x.st.Network == Instagram {
		return InstagramMaxLength
	}
	return FacebookMaxLength
}

// Call runs one social.publishing operation.
func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if op == "account.insights" {
		days, err := social.InsightRange(args)
		if err != nil {
			return nil, err
		}
		pg, err := x.thePage()
		if err != nil {
			return nil, err
		}
		return x.insights(pg, days)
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
	pg, err := x.thePage()
	if err != nil {
		return nil, err
	}
	switch op {
	case "check":
		return json.RawMessage(`{"ok":true}`), nil
	case "account.check":
		a := social.Account{Network: Facebook, Handle: pg.Name, Name: pg.Name, URL: pg.Link, MaxLength: FacebookMaxLength, MaxImages: MaxImages}
		if x.st.Network == Instagram {
			a = social.Account{Network: Instagram, Handle: pg.IGUser, Name: pg.IGName, URL: "https://www.instagram.com/" + pg.IGUser, MaxLength: InstagramMaxLength, MaxImages: MaxImages}
		}
		return json.Marshal(a)
	case "post.create":
		return x.create(pg, in.Key, in.Text, in.Images)
	case "post.delete":
		if in.ID == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.delete needs an id")
		}
		if x.st.Network == Instagram {
			return nil, connectors.Errorf(connectors.CodeNotSupported, "Instagram's API cannot delete a post; delete it in the Instagram app")
		}
		var res struct{ Success bool }
		err := x.call(http.MethodDelete, "/"+url.PathEscape(in.ID), pg.Token, nil, nil, "", &res)
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			return json.RawMessage(`{"deleted":false}`), nil
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"deleted": res.Success})
	case "post.metrics":
		if len(in.IDs) == 0 || len(in.IDs) > social.MaxMetricsIDs {
			return nil, connectors.Errorf(connectors.CodeInvalid, "post.metrics takes 1 to %d ids, not %d", social.MaxMetricsIDs, len(in.IDs))
		}
		return x.metrics(pg, in.IDs)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "social.meta has no operation %s", op)
}

// photo uploads an image as an unpublished Page photo: its id.
func (x *Session) photo(pg *page, im social.Image, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("published", "false")
	if im.Alt != "" {
		_ = mw.WriteField("alt_text_custom", im.Alt)
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="source"; filename=%q`, im.Name))
	h.Set("Content-Type", im.ContentType)
	w, _ := mw.CreatePart(h)
	_, _ = w.Write(data)
	_ = mw.Close()
	var res struct{ ID string }
	if err := x.call(http.MethodPost, "/"+pg.ID+"/photos", pg.Token, nil, &buf, mw.FormDataContentType(), &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

// photoURL is where Facebook serves an uploaded photo, the largest size.
func (x *Session) photoURL(pg *page, id string) (string, error) {
	var res struct {
		Images []struct {
			Source string
			Width  int
		}
	}
	if err := x.call(http.MethodGet, "/"+id, pg.Token, url.Values{"fields": {"images"}}, nil, "", &res); err != nil {
		return "", err
	}
	best, w := "", -1
	for _, im := range res.Images {
		if im.Width > w {
			best, w = im.Source, im.Width
		}
	}
	if best == "" {
		return "", connectors.Errorf(connectors.CodeUnavailable, "Facebook gave no address for photo %s", id)
	}
	return best, nil
}

func (x *Session) create(pg *page, key, text string, images []social.Image) (json.RawMessage, error) {
	if key == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs a key")
	}
	x.publishMu.Lock()
	defer x.publishMu.Unlock()
	if p, ok := x.keys[key]; ok {
		return json.Marshal(p)
	}
	if l := social.Length(text); l > x.maxLength() {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the text is %d characters; %s takes at most %d", l, x.st.Network, x.maxLength())
	}
	data, err := social.CheckImages(images, MaxImages, MaxImageBytes, base64.StdEncoding.DecodeString)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post needs text or an image")
	}
	var post social.Post
	if x.st.Network == Instagram {
		post, err = x.createInstagram(pg, text, images, data)
	} else {
		post, err = x.createFacebook(pg, text, images, data)
	}
	if err != nil {
		return nil, err
	}
	post.Key = key
	x.keys[key] = post
	return json.Marshal(post)
}

func (x *Session) createFacebook(pg *page, text string, images []social.Image, data [][]byte) (social.Post, error) {
	form := url.Values{}
	if text != "" {
		form.Set("message", text)
	}
	var posted []social.PostedImage
	for i, im := range images {
		id, err := x.photo(pg, im, data[i])
		if err != nil {
			return social.Post{}, err
		}
		form.Set(fmt.Sprintf("attached_media[%d]", i), fmt.Sprintf(`{"media_fbid":%q}`, id))
		posted = append(posted, social.PostedImage{URL: "https://www.facebook.com/photo/?fbid=" + id, Alt: im.Alt})
	}
	var res struct{ ID string }
	if err := x.call(http.MethodPost, "/"+pg.ID+"/feed", pg.Token, form, nil, "", &res); err != nil {
		return social.Post{}, err
	}
	var got struct {
		Permalink string `json:"permalink_url"`
		Created   string `json:"created_time"`
	}
	_ = x.call(http.MethodGet, "/"+res.ID, pg.Token, url.Values{"fields": {"permalink_url,created_time"}}, nil, "", &got)
	return social.Post{ID: res.ID, URL: orElse(got.Permalink, "https://www.facebook.com/"+res.ID), Text: text, Images: posted, Posted: x.when(got.Created)}, nil
}

func (x *Session) createInstagram(pg *page, text string, images []social.Image, data [][]byte) (social.Post, error) {
	if len(images) == 0 {
		return social.Post{}, connectors.Errorf(connectors.CodeInvalid, "Instagram takes no post without an image")
	}
	var urls []string
	for i, im := range images {
		id, err := x.photo(pg, im, data[i])
		if err != nil {
			return social.Post{}, err
		}
		u, err := x.photoURL(pg, id)
		if err != nil {
			return social.Post{}, err
		}
		urls = append(urls, u)
	}
	container := func(form url.Values) (string, error) {
		var res struct{ ID string }
		if err := x.call(http.MethodPost, "/"+pg.IG+"/media", pg.Token, form, nil, "", &res); err != nil {
			return "", err
		}
		return res.ID, nil
	}
	var creation string
	var err error
	if len(images) == 1 {
		creation, err = container(url.Values{"image_url": {urls[0]}, "caption": {text}, "alt_text": {images[0].Alt}})
	} else {
		var children []string
		for i, u := range urls {
			c, err := container(url.Values{"image_url": {u}, "is_carousel_item": {"true"}, "alt_text": {images[i].Alt}})
			if err != nil {
				return social.Post{}, err
			}
			children = append(children, c)
		}
		creation, err = container(url.Values{"media_type": {"CAROUSEL"}, "children": {strings.Join(children, ",")}, "caption": {text}})
	}
	if err != nil {
		return social.Post{}, err
	}
	for i := 0; ; i++ {
		var st struct {
			Status string `json:"status_code"`
		}
		if err := x.call(http.MethodGet, "/"+creation, pg.Token, url.Values{"fields": {"status_code"}}, nil, "", &st); err != nil {
			return social.Post{}, err
		}
		if st.Status == "FINISHED" || st.Status == "" {
			break
		}
		if st.Status == "ERROR" || st.Status == "EXPIRED" {
			return social.Post{}, connectors.Errorf(connectors.CodeInvalid, "Instagram could not prepare the post (%s)", st.Status)
		}
		if i >= 30 {
			return social.Post{}, connectors.Errorf(connectors.CodeUnavailable, "Instagram is still preparing the post; try again")
		}
		time.Sleep(x.o.poll())
	}
	var res struct{ ID string }
	if err := x.call(http.MethodPost, "/"+pg.IG+"/media_publish", pg.Token, url.Values{"creation_id": {creation}}, nil, "", &res); err != nil {
		return social.Post{}, err
	}
	var got struct{ Permalink, Timestamp string }
	_ = x.call(http.MethodGet, "/"+res.ID, pg.Token, url.Values{"fields": {"permalink,timestamp"}}, nil, "", &got)
	var posted []social.PostedImage
	for i, im := range images {
		posted = append(posted, social.PostedImage{URL: urls[i], Alt: im.Alt})
	}
	return social.Post{ID: res.ID, URL: orElse(got.Permalink, "https://www.instagram.com/"+pg.IGUser), Text: text, Images: posted, Posted: x.when(got.Timestamp)}, nil
}

func orElse(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

// when is a Graph time (2026-12-10T15:00:00+0000) as RFC 3339, else now.
func (x *Session) when(s string) string {
	for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return x.o.now().Format(time.RFC3339)
}

func intp(n int) *int { return &n }

type insightValues struct {
	Data []struct {
		Name   string `json:"name"`
		Values []struct {
			Value   json.RawMessage `json:"value"`
			EndTime string          `json:"end_time"`
		} `json:"values"`
	} `json:"data"`
}

func number(raw json.RawMessage) (int, bool) {
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return int(n), true
}

func (x *Session) metrics(pg *page, ids []string) (json.RawMessage, error) {
	out := struct {
		Metrics []social.Metrics `json:"metrics"`
		Missing []string         `json:"missing,omitempty"`
	}{Metrics: []social.Metrics{}}
	at := x.o.now().Format(time.RFC3339)
	for _, id := range ids {
		m := social.Metrics{ID: id, At: at}
		var err error
		if x.st.Network == Instagram {
			var res struct {
				Likes    int `json:"like_count"`
				Comments int `json:"comments_count"`
			}
			if err = x.call(http.MethodGet, "/"+url.PathEscape(id), pg.Token, url.Values{"fields": {"like_count,comments_count"}}, nil, "", &res); err == nil {
				m.Likes, m.Replies = intp(res.Likes), intp(res.Comments)
				var ins insightValues
				if x.call(http.MethodGet, "/"+url.PathEscape(id)+"/insights", pg.Token, url.Values{"metric": {"views,shares"}}, nil, "", &ins) == nil {
					for _, d := range ins.Data {
						if len(d.Values) == 0 {
							continue
						}
						if n, ok := number(d.Values[0].Value); ok {
							switch d.Name {
							case "views":
								m.Impressions = intp(n)
							case "shares":
								m.Reposts = intp(n)
							}
						}
					}
				}
			}
		} else {
			var res struct {
				Reactions struct {
					Summary struct {
						Total int `json:"total_count"`
					} `json:"summary"`
				} `json:"reactions"`
				Comments struct {
					Summary struct {
						Total int `json:"total_count"`
					} `json:"summary"`
				} `json:"comments"`
				Shares struct{ Count int } `json:"shares"`
			}
			if err = x.call(http.MethodGet, "/"+url.PathEscape(id), pg.Token, url.Values{"fields": {"reactions.summary(total_count).limit(0),comments.summary(total_count).limit(0),shares"}}, nil, "", &res); err == nil {
				m.Likes, m.Replies, m.Reposts = intp(res.Reactions.Summary.Total), intp(res.Comments.Summary.Total), intp(res.Shares.Count)
				var ins insightValues
				if x.call(http.MethodGet, "/"+url.PathEscape(id)+"/insights", pg.Token, url.Values{"metric": {"post_impressions,post_clicks"}}, nil, "", &ins) == nil {
					for _, d := range ins.Data {
						if len(d.Values) == 0 {
							continue
						}
						if n, ok := number(d.Values[0].Value); ok {
							switch d.Name {
							case "post_impressions":
								m.Impressions = intp(n)
							case "post_clicks":
								m.Clicks = intp(n)
							}
						}
					}
				}
			}
		}
		if ce, ok := err.(*connectors.Error); ok && ce.Code == connectors.CodeNotFound {
			out.Missing = append(out.Missing, id)
			continue
		}
		if err != nil {
			return nil, err
		}
		out.Metrics = append(out.Metrics, m)
	}
	return json.Marshal(out)
}

// insights reads the account's daily counts. A Graph daily value's
// end_time is the start of the next day in Pacific time (07:00 or 08:00
// UTC); it counts for the day before it, so the day is the UTC date
// twelve hours earlier.
func (x *Session) insights(pg *page, days []string) (json.RawMessage, error) {
	from, _ := time.Parse(time.DateOnly, days[0])
	until, _ := time.Parse(time.DateOnly, days[len(days)-1])
	params := url.Values{"period": {"day"}, "since": {from.Format(time.DateOnly)}, "until": {until.AddDate(0, 0, 1).Format(time.DateOnly)}}
	id, names := pg.ID, map[string]string{"page_follows": "followers", "page_impressions_unique": "reach", "page_impressions": "impressions", "page_post_engagements": "engagements", "page_views_total": "profileViews"}
	out := social.Insights{Days: []social.InsightDay{}}
	metrics := "page_follows,page_impressions_unique,page_impressions,page_post_engagements,page_views_total"
	if x.st.Network == Instagram {
		id, names = pg.IG, map[string]string{"follower_count": "followers", "reach": "reach", "profile_views": "profileViews"}
		metrics = "follower_count,reach,profile_views"
		out.Unsupported = []string{"impressions", "engagements"}
	}
	params.Set("metric", metrics)
	var ins insightValues
	if err := x.call(http.MethodGet, "/"+id+"/insights", pg.Token, params, nil, "", &ins); err != nil {
		return nil, err
	}
	byDay := map[string]*social.InsightDay{}
	for _, d := range ins.Data {
		field := names[d.Name]
		for _, v := range d.Values {
			end, err := time.Parse("2006-01-02T15:04:05-0700", v.EndTime)
			if err != nil {
				continue
			}
			day := end.UTC().Add(-12 * time.Hour).Format(time.DateOnly)
			if day < days[0] || day > days[len(days)-1] {
				continue
			}
			n, ok := number(v.Value)
			if !ok {
				continue
			}
			row := byDay[day]
			if row == nil {
				row = &social.InsightDay{Day: day}
				byDay[day] = row
			}
			switch field {
			case "followers":
				row.Followers = intp(n)
			case "reach":
				row.Reach = intp(n)
			case "impressions":
				row.Impressions = intp(n)
			case "engagements":
				row.Engagements = intp(n)
			case "profileViews":
				row.ProfileViews = intp(n)
			}
		}
	}
	for _, d := range days {
		if row := byDay[d]; row != nil {
			out.Days = append(out.Days, *row)
		}
	}
	return json.Marshal(out)
}
