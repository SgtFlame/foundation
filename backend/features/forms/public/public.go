// Package public serves published public forms at /f/<token> (forge 45b):
// Axiom's first page for visitors who have no account. Pages are rendered
// on the server with html/template and work without JavaScript; a
// submission is sent as form.submit by the submitter principal, which may
// do nothing else. Spam is held back by a honeypot, a signed render time
// with a nonce that is used once, and per-visitor rate limits kept in
// JetStream so every process shares them (Forms.md › Built in forge 45b).
package public

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/forms"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
)

var log = logging.In("forms").Tags("public")

// Path is where public forms are served; a form's link is Path + token.
const Path = "/f/"

// Limits are what a public form allows. The zero value is the defaults.
type Limits struct {
	// PerVisitor is how many submissions one visitor (an address hash) may
	// send a form a minute, with a burst of as many (5).
	PerVisitor float64
	// PerForm is how many submissions a form takes a second from everyone,
	// with a burst of ten seconds' worth (50).
	PerForm float64
	// MinFill is the least time between rendering a page and submitting it
	// that a person takes (3 s); faster is discarded as a bot.
	MinFill time.Duration
	// MaxAge is how long a rendered page may be submitted (6 h).
	MaxAge time.Duration
	// MaxBody is the largest form body taken, in bytes (256 KiB), files
	// aside.
	MaxBody int64
	// MaxFile is the largest file a visitor may attach (10 MiB), and
	// MaxFiles how many one submission may carry (5).
	MaxFile  int64
	MaxFiles int
}

func (l Limits) withDefaults() Limits {
	if l.PerVisitor <= 0 {
		l.PerVisitor = 5
	}
	if l.PerForm <= 0 {
		l.PerForm = 50
	}
	if l.MinFill == 0 {
		l.MinFill = 3 * time.Second
	}
	if l.MaxAge <= 0 {
		l.MaxAge = 6 * time.Hour
	}
	if l.MaxBody <= 0 {
		l.MaxBody = 256 << 10
	}
	if l.MaxFile <= 0 {
		l.MaxFile = 10 << 20
	}
	if l.MaxFiles <= 0 {
		l.MaxFiles = 5
	}
	return l
}

// Deps are what the server reads and writes through.
type Deps struct {
	Records data.Deps
	// JetStream is a tenant's JetStream (project.Projections.JetStreamFor),
	// where the signing key, used nonces and rate limits are kept.
	JetStream func(ctx context.Context, tenant uint64) (jetstream.JetStream, error)
	Limits    Limits
	// Now is the clock (time.Now when nil), for tests.
	Now func() time.Time
}

// Server serves the public forms.
type Server struct {
	Deps func() Deps
}

// Register adds the public routes to router (outside /api/v1: no session).
func Register(router gin.IRouter, deps func() Deps) {
	s := &Server{Deps: deps}
	router.GET(Path+":token", s.get)
	router.POST(Path+":token", s.post)
	router.POST(Path+":token/upload", s.upload)
	router.GET(Path+":token/embed.js", s.embed)
}

//go:embed templates/*.html static/*.js
var files embed.FS

// script is the page's script: the conditions, then the behaviour.
var script = func() template.JS {
	a, _ := files.ReadFile("static/conditions.js")
	b, _ := files.ReadFile("static/page.js")
	return template.JS(string(a) + "\n" + string(b))
}()

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"json": func(v any) string { b, _ := json.Marshal(v); return string(b) },
	"inc":  func(i int) int { return i + 1 },
}).ParseFS(files, "templates/*.html"))

func (s *Server) now(d Deps) time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// published is a public form found by its token.
type published struct {
	tenant uint64
	form   data.Record
	def    forms.Definition
}

// find reads the published public form a token names, as the forms
// service; anything else (unknown, unpublished, internal) is not found.
func find(ctx context.Context, d Deps, token string) (published, bool) {
	tenant, ok := forms.TenantOfToken(token)
	if !ok {
		return published{}, false
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipalFor(tenant, "forms")}
	raw, _ := json.Marshal(token)
	res, err := data.Find(args, d.Records, data.Query{Entity: forms.EntityForm, Where: map[string]json.RawMessage{"token": raw}, Limit: 1})
	if err != nil || len(res.Records) == 0 {
		return published{}, false
	}
	r := res.Records[0]
	var audience string
	_ = json.Unmarshal(r["audience"], &audience)
	var def forms.Definition
	if audience != "public" || len(r["published"]) == 0 || json.Unmarshal(r["published"], &def) != nil || def.Entity == "" {
		return published{}, false
	}
	return published{tenant: tenant, form: r, def: def}, true
}

// view is what the page template draws.
type view struct {
	Title, Description, Action, Upload, Stamp, Error, Message string
	Script                                                    template.JS
	// Pages are the form's steps; a form without pages has one, untitled
	Pages  []pageView
	Errors []problemView
	Done   bool
	// Multipart is set when the form has a file field
	Multipart bool
}

// pageView is one step of a form.
type pageView struct {
	Title  string
	Index  int
	Fields []fieldView
}

type fieldView struct {
	ID, Kind, Input, Label, Help, Value string
	Required, Checked, Layout           bool
	// a file field: what it takes, and the file attached already
	Accept, FileName, FileSize string
	Options                    []optionView
	Condition                  string // JSON, for the page's script
	Error                      string
}

type optionView struct {
	ID, Name string
	Selected bool
}

type problemView struct{ Field, Message string }

// inputOf is the HTML input a field kind is drawn with.
func inputOf(kind string) string {
	switch kind {
	case "number", "decimal", "money":
		return "number"
	case "bool":
		return "checkbox"
	case "date":
		return "date"
	case "dateTime":
		return "datetime-local"
	case "longText", "markdown", "richText":
		return "textarea"
	case "enum":
		return "select"
	case "multiEnum", "tags":
		return "checkboxes"
	case forms.KindFile:
		return "file"
	}
	if strings.Contains(strings.ToLower(kind), "email") {
		return "email"
	}
	return "text"
}

func (s *Server) render(c *gin.Context, status int, d Deps, p published, values url.Values, probs []forms.Problem, msg string) {
	v := view{Title: p.def.Title, Action: c.Request.URL.RequestURI(), Upload: Path + c.Param("token") + "/upload", Error: msg, Script: script}
	_ = json.Unmarshal(p.form["description"], &v.Description)
	stamp, err := s.stamp(c.Request.Context(), d, p)
	if err != nil {
		log.Error(c.Request.Context(), err, "forms: cannot sign a public page")
		c.String(http.StatusServiceUnavailable, "This form cannot be shown right now.")
		return
	}
	v.Stamp = stamp
	k, _ := key(c.Request.Context(), d, p.tenant)
	pageAt := map[string]int{}
	for _, pg := range p.def.Pages {
		pageAt[pg.ID] = len(v.Pages)
		v.Pages = append(v.Pages, pageView{Title: pg.Title, Index: len(v.Pages)})
	}
	rest := -1 // the page of fields on no known page
	byField := map[string]string{}
	for _, pr := range probs {
		id := strings.TrimPrefix(pr.Path, "answers.")
		byField[id] = pr.Message
		v.Errors = append(v.Errors, problemView{Field: id, Message: pr.Message})
	}
	for _, f := range p.def.Order() {
		if f.Kind == forms.KindHidden || f.Kind == forms.KindPageBreak {
			continue
		}
		fv := fieldView{ID: f.ID, Kind: f.Kind, Input: inputOf(f.Kind), Label: f.Label, Help: f.Help, Required: f.Required, Layout: !forms.Holds(f.Kind), Error: byField[f.ID]}
		if f.Kind == forms.KindFile {
			v.Multipart = true
			fv.Accept = acceptAttr(f)
			if ref, ok := readRef(k, p.def.ID, values.Get(f.ID)); ok && values != nil {
				fv.FileName, fv.FileSize = ref.Name, sizeText(ref.Size)
			} else {
				fv.Value = ""
			}
		}
		if f.Condition != nil {
			b, _ := json.Marshal(f.Condition)
			fv.Condition = string(b)
		}
		if values != nil {
			fv.Value = values.Get(f.ID)
			fv.Checked = fv.Value != ""
		}
		chosen := map[string]bool{}
		for _, x := range values[f.ID] {
			chosen[x] = true
		}
		for _, o := range f.Options {
			name := o.Name
			if name == "" {
				name = o.ID
			}
			fv.Options = append(fv.Options, optionView{ID: o.ID, Name: name, Selected: chosen[o.ID]})
		}
		at, ok := pageAt[f.Page]
		if !ok {
			if rest < 0 {
				rest = len(v.Pages)
				v.Pages = append(v.Pages, pageView{Index: rest})
			}
			at = rest
		}
		v.Pages[at].Fields = append(v.Pages[at].Fields, fv)
	}
	// steps without fields are left out
	kept := v.Pages[:0]
	for _, pg := range v.Pages {
		if len(pg.Fields) > 0 {
			pg.Index = len(kept)
			kept = append(kept, pg)
		}
	}
	v.Pages = kept
	page(c, status, v)
}

func page(c *gin.Context, status int, v view) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors *; base-uri 'none'")
	c.Status(status)
	if err := pages.ExecuteTemplate(c.Writer, "form.html", v); err != nil {
		log.Error(c.Request.Context(), err, "forms: cannot render a public page")
	}
}

func notFound(c *gin.Context) {
	page(c, http.StatusNotFound, view{Title: "Form not found", Message: "This form does not exist or is not taking answers.", Done: true})
}

func (s *Server) get(c *gin.Context) {
	d := s.Deps()
	p, ok := find(c.Request.Context(), d, c.Param("token"))
	if !ok {
		notFound(c)
		return
	}
	s.render(c, http.StatusOK, d, p, nil, nil, "")
}

// Honeypot is the name of the field people never see or fill.
const Honeypot = "website"

// StampField carries the signed render time and nonce.
const StampField = "_stamp"

func (s *Server) post(c *gin.Context) {
	d := s.Deps()
	l := d.Limits.withDefaults()
	ctx := c.Request.Context()
	p, ok := find(ctx, d, c.Param("token"))
	if !ok {
		notFound(c)
		return
	}
	multi := strings.HasPrefix(c.ContentType(), "multipart/")
	limit := l.MaxBody
	if multi {
		limit += int64(l.MaxFiles)*l.MaxFile + 64<<10
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	var err error
	if multi {
		err = c.Request.ParseMultipartForm(1 << 20)
		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}
	} else {
		err = c.Request.ParseForm()
	}
	if err != nil {
		page(c, http.StatusRequestEntityTooLarge, view{Title: p.def.Title, Message: "That was too much to send.", Done: true})
		return
	}
	values := c.Request.PostForm
	visitor := visitorOf(c.Request, p.tenant)
	now := s.now(d)
	allowed, err := s.allow(ctx, d, l, p, "visitor."+p.def.ID+"."+visitor, l.PerVisitor, now)
	if err == nil && allowed {
		allowed, err = s.allowForm(ctx, d, l, p, now)
	}
	if err == nil && !allowed {
		c.Header("Retry-After", "60")
		page(c, http.StatusTooManyRequests, view{Title: p.def.Title, Message: "Too many submissions. Please wait a minute and try again.", Done: true})
		return
	}
	if err != nil {
		log.Error(ctx, err, "forms: rate limits unavailable")
		c.String(http.StatusServiceUnavailable, "This form cannot take answers right now.")
		return
	}
	confirm := func() { s.confirm(c, p) }
	// A filled honeypot, a page sent too fast or too late, or a page sent
	// twice is thanked and dropped, so a bot learns nothing
	if values.Get(Honeypot) != "" {
		confirm()
		return
	}
	if !s.checkStamp(ctx, d, p, values.Get(StampField), now, l) {
		confirm()
		return
	}
	answers := answersOf(p.def, values)
	fileAnswers, refs, fileProbs, err := s.files(ctx, d, l, p, c.Request.MultipartForm, values)
	if err != nil {
		log.Error(ctx, err, "forms: cannot keep a visitor's files")
		c.String(http.StatusServiceUnavailable, "This form cannot take files right now.")
		return
	}
	for id, a := range fileAnswers {
		answers[id] = a
	}
	// what is drawn again: the signed references in place of the files
	for id, r := range refs {
		values[id] = []string{r}
	}
	if len(fileProbs) > 0 {
		s.render(c, http.StatusUnprocessableEntity, d, p, values, fileProbs, "")
		return
	}
	query := map[string]string{}
	for k, vs := range c.Request.URL.Query() {
		if len(vs) > 0 {
			query[k] = vs[0]
		}
	}
	args, _ := json.Marshal(map[string]any{"form": p.def.ID, "answers": answers, "query": query,
		"source": map[string]any{"referrer": c.Request.Referer(), "ipHash": visitor}})
	sa := features.ServiceArgs{Ctx: ctx, Principal: features.SubmitterPrincipal(p.tenant, p.def.ID)}
	res := d.Records.Bus.Execute(bus.Request{ServiceArgs: sa, ID: "submit-" + randomHex(12), Type: forms.SubmitID, Args: args})
	if res.Common.Code < 300 {
		confirm()
		return
	}
	var probs []forms.Problem
	msg := ""
	for _, pr := range res.Problems {
		if strings.HasPrefix(pr.Path, "answers.") {
			probs = append(probs, forms.Problem{Path: pr.Path, Code: pr.Code, Message: pr.Message})
		} else if msg == "" {
			msg = pr.Message
		}
	}
	if len(probs) == 0 && msg == "" {
		msg = "Your answers could not be sent. Please try again."
		log.With("code", res.Common.Code).Warn(ctx, "forms: a public submission failed: %s", res.Common.Message)
	}
	s.render(c, http.StatusUnprocessableEntity, d, p, values, probs, msg)
}

// confirm shows the form's confirmation, or goes to its redirect.
func (s *Server) confirm(c *gin.Context, p published) {
	var conf struct {
		Message  string `json:"message"`
		Redirect string `json:"redirect"`
	}
	_ = json.Unmarshal(p.form["confirmation"], &conf)
	if u, err := url.Parse(conf.Redirect); err == nil && conf.Redirect != "" && (u.Scheme == "https" || (u.Scheme == "" && u.Host == "" && strings.HasPrefix(conf.Redirect, "/"))) {
		c.Redirect(http.StatusSeeOther, conf.Redirect)
		return
	}
	if conf.Message == "" {
		conf.Message = "Thank you. Your answers were sent."
	}
	page(c, http.StatusOK, view{Title: p.def.Title, Message: conf.Message, Done: true})
}

// answersOf reads a form body into answers by field id, by each field's
// kind: a checkbox is true or false, numbers are numbers, several choices
// a list, the rest text; empty answers are left out.
func answersOf(def forms.Definition, values url.Values) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	put := func(id string, v any) { out[id], _ = json.Marshal(v) }
	for _, f := range def.Fields {
		if !forms.Holds(f.Kind) || f.Kind == forms.KindHidden || f.Kind == forms.KindFile {
			continue
		}
		vs := values[f.ID]
		switch inputOf(f.Kind) {
		case "checkbox":
			put(f.ID, len(vs) > 0 && vs[0] != "")
		case "checkboxes":
			var list []string
			for _, x := range vs {
				if x != "" {
					list = append(list, x)
				}
			}
			if len(list) > 0 {
				put(f.ID, list)
			}
		case "number":
			x := strings.TrimSpace(values.Get(f.ID))
			if x == "" {
				continue
			}
			if f.Kind == "number" {
				if n, err := strconv.ParseFloat(x, 64); err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) {
					put(f.ID, n)
					continue
				}
			}
			put(f.ID, x)
		default:
			if x := strings.TrimSpace(values.Get(f.ID)); x != "" {
				put(f.ID, x)
			}
		}
	}
	return out
}

// visitorOf is a visitor's address hashed with the tenant, so no address
// is kept: the client IP the server sees (behind a proxy, gin's trusted
// headers decide).
func visitorOf(r *http.Request, tenant uint64) string {
	ip := r.RemoteAddr
	if h, _, err := net.SplitHostPort(ip); err == nil {
		ip = h
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("forms|%d|%s", tenant, ip)))
	return hex.EncodeToString(sum[:12])
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Buckets, per tenant (the tenant id first among the names' numbers).
func keysBucket(tenant uint64) string   { return fmt.Sprintf("forms_keys_%d", tenant) }
func noncesBucket(tenant uint64) string { return fmt.Sprintf("forms_nonces_%d", tenant) }
func ratesBucket(tenant uint64) string  { return fmt.Sprintf("forms_rates_%d", tenant) }

func kvOf(ctx context.Context, d Deps, tenant uint64, bucket, about string, ttl time.Duration) (jetstream.KeyValue, error) {
	js, err := d.JetStream(ctx, tenant)
	if err != nil {
		return nil, err
	}
	kv, err := js.KeyValue(ctx, bucket)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		kv, err = js.CreateKeyValue(ctx, natsd.KV(jetstream.KeyValueConfig{Bucket: bucket, History: 1, TTL: ttl, Description: about}))
		if errors.Is(err, jetstream.ErrBucketExists) {
			kv, err = js.KeyValue(ctx, bucket)
		}
	}
	return kv, err
}

func rates(ctx context.Context, d Deps, tenant uint64) (jetstream.KeyValue, error) {
	return kvOf(ctx, d, tenant, ratesBucket(tenant), "Public forms' rate limits (forge 45b)", 10*time.Minute)
}

// key is the tenant's key for signing public pages: made once, shared by
// every process.
func key(ctx context.Context, d Deps, tenant uint64) ([]byte, error) {
	kv, err := kvOf(ctx, d, tenant, keysBucket(tenant), "Public forms' signing key (forge 45b)", 0)
	if err != nil {
		return nil, err
	}
	if e, err := kv.Get(ctx, "signing"); err == nil {
		return e.Value(), nil
	} else if !errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil, err
	}
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, err
	}
	if _, err := kv.Create(ctx, "signing", k); err != nil && !errors.Is(err, jetstream.ErrKeyExists) {
		return nil, err
	}
	e, err := kv.Get(ctx, "signing")
	if err != nil {
		return nil, err
	}
	return e.Value(), nil
}

// stamp signs the render time and a fresh nonce for one form:
// "<unix ms>.<nonce>.<mac>".
func (s *Server) stamp(ctx context.Context, d Deps, p published) (string, error) {
	k, err := key(ctx, d, p.tenant)
	if err != nil {
		return "", err
	}
	body := strconv.FormatInt(s.now(d).UnixMilli(), 10) + "." + randomHex(12)
	return body + "." + mac(k, p.def.ID, body), nil
}

func mac(k []byte, form, body string) string {
	h := hmac.New(sha256.New, k)
	h.Write([]byte(form + "|" + body))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// checkStamp accepts a page's stamp once: signed for this form, rendered
// at least MinFill and at most MaxAge ago, its nonce not used before.
func (s *Server) checkStamp(ctx context.Context, d Deps, p published, st string, now time.Time, l Limits) bool {
	parts := strings.Split(st, ".")
	if len(parts) != 3 {
		return false
	}
	k, err := key(ctx, d, p.tenant)
	if err != nil {
		return false
	}
	body := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(mac(k, p.def.ID, body)), []byte(parts[2])) {
		return false
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	age := now.Sub(time.UnixMilli(ms))
	if age < l.MinFill || age > l.MaxAge {
		return false
	}
	kv, err := kvOf(ctx, d, p.tenant, noncesBucket(p.tenant), "Public forms' used page nonces (forge 45b)", l.MaxAge+time.Minute)
	if err != nil {
		return false
	}
	_, err = kv.Create(ctx, parts[1], []byte(p.def.ID))
	return err == nil
}

// allow takes one from a visitor's bucket of perMinute a minute (burst as
// many), shared by every process.
func (s *Server) allow(ctx context.Context, d Deps, l Limits, p published, key string, perMinute float64, now time.Time) (bool, error) {
	kv, err := rates(ctx, d, p.tenant)
	if err != nil {
		return false, err
	}
	ok, _, err := take(ctx, kv, key, perMinute/60, perMinute, now)
	return ok, err
}

// allowForm takes one from the form's bucket for everyone.
func (s *Server) allowForm(ctx context.Context, d Deps, l Limits, p published, now time.Time) (bool, error) {
	kv, err := rates(ctx, d, p.tenant)
	if err != nil {
		return false, err
	}
	ok, _, err := take(ctx, kv, "form."+p.def.ID, l.PerForm, l.PerForm*10, now)
	return ok, err
}
