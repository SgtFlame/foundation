package nexus_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
	"gorm.io/gorm"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	nexusfiles "github.com/SgtFlame/foundation/backend/features/nexus/files"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

const pngHead = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

// fileServer is one process serving messages' files; a request names its
// user in X-User, and a guest (60 and up) uses the guest's routes.
type fileServer struct {
	t *testing.T
	h http.Handler
	d nexusfiles.Deps
}

func (s *stack) fileServer(st nexusfiles.Settings, now func() time.Time) *fileServer {
	d := nexusfiles.Deps{Records: s.data, Files: recordsfiles.New(s.srv.JS()), Now: now,
		JetStreamFor: func(context.Context, uint64) (jetstream.JetStream, error) { return s.srv.JS(), nil },
		Settings:     func(context.Context, uint64) nexusfiles.Settings { return st }}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	who := func(r *http.Request) (features.Principal, error) {
		var u uint64
		if _, err := fmt.Sscan(r.Header.Get("X-User"), &u); err != nil {
			return features.Principal{}, errors.New("no session")
		}
		return features.Principal{Kind: features.PrincipalUser, UserID: u, TenantID: 1}, nil
	}
	r.Use(rest.Middleware(rest.WithAuthenticate(func(r *http.Request) (features.Principal, error) {
		if p, err := who(r); err == nil {
			return p, nil
		}
		return features.AnonymousPrincipal(), nil
	})))
	nexusfiles.Register(r, func() nexusfiles.Deps { return d }, nexusfiles.Sessions{Guest: who,
		Member: func(args features.ServiceArgs, _ string) (features.ServiceArgs, *features.ServiceResponse) {
			return args, nil
		}})
	return &fileServer{t: s.t, h: r, d: d}
}

func (f *fileServer) base(as uint64) string {
	if as >= 60 {
		return nexusfiles.GuestPath + "1/"
	}
	return nexusfiles.MemberPath + "1/"
}

func (f *fileServer) send(as uint64, req *http.Request) *httptest.ResponseRecorder {
	if as != 0 {
		req.Header.Set("X-User", fmt.Sprint(as))
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

func (f *fileServer) upload(as uint64, channel, name, content string) (*records.FileRef, *httptest.ResponseRecorder) {
	f.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	_ = m.WriteField("channel", channel)
	p, _ := m.CreateFormFile("file", name)
	_, _ = p.Write([]byte(content))
	_ = m.Close()
	req := httptest.NewRequest("POST", f.base(as)+"upload", &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	w := f.send(as, req)
	var out nexusfiles.Response
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.File, w
}

func (f *fileServer) must(as uint64, channel, name, content string) records.FileRef {
	f.t.Helper()
	ref, w := f.upload(as, channel, name, content)
	if w.Code != 200 || ref == nil {
		f.t.Fatalf("%d cannot attach %s: %d %s", as, name, w.Code, w.Body)
	}
	return *ref
}

func (f *fileServer) refused(as uint64, channel, name, content string, code int, want string) *httptest.ResponseRecorder {
	f.t.Helper()
	_, w := f.upload(as, channel, name, content)
	if w.Code != code || !strings.Contains(w.Body.String(), want) {
		f.t.Errorf("%d attaching %s: %d %s, want %d %q", as, name, w.Code, w.Body, code, want)
	}
	return w
}

func (f *fileServer) open(as uint64, message, file string) *httptest.ResponseRecorder {
	return f.send(as, httptest.NewRequest("GET", f.base(as)+url.PathEscape(message)+"/"+url.PathEscape(file), nil))
}

// Forge 68v-1: guests and members attach files to messages where their
// role in the space lets them, within limits every process shares, and the
// bytes no message holds are removed.
func TestGuestFiles(t *testing.T) {
	const gus, vic, zed = 60, 61, 62 // guests: a writer, a viewer, and one of no space
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, _, u uint64) (bool, error) { return u >= 60, nil })
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	var ahead atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	three := 3
	one := s.fileServer(nexusfiles.Settings{}, now)
	two := s.fileServer(nexusfiles.Settings{}, now) // a second process
	few := s.fileServer(nexusfiles.Settings{PerHour: &three}, now)
	data.GuardFiles("nexus", nexusfiles.Guard{Deps: func() nexusfiles.Deps { return one.d }})
	t.Cleanup(func() { data.GuardFiles("nexus", nil) })

	s.ok(ana, "space.create", "sp", map[string]any{"name": "Beta", "private": true})
	for u, role := range map[uint64]string{gus: "writer", vic: "viewer", bo: "writer"} {
		s.ok(ana, "space.addMember", "sp", map[string]any{"user": fmt.Sprint(u), "role": role})
		until(t, "in general", func() bool { return s.get(ana, nexus.EntityMember, fmt.Sprint("sp-general-", u)) != nil })
	}
	asGuest := func(u uint64, command, target string, args any) bus.Result {
		raw, _ := json.Marshal(args)
		p := user(u)
		p.Principal.Guest = true
		return s.bus.Execute(bus.Request{ServiceArgs: p, ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: "nexus." + command, Target: target, Args: raw})
	}
	why := func(r bus.Result) string { return fmt.Sprint(r.Common.Message, r.Problems) }

	// A guest attaches through one process; members and guests open it
	// through the other
	shot := one.must(gus, "sp-general", `C:\shots\broken.png`, pngHead+"pixels")
	if shot.Name != "broken.png" || shot.ContentType != "image/png" {
		t.Errorf("the reference is %+v", shot)
	}
	if res := asGuest(gus, "message.post", "m1", map[string]any{"channel": "sp-general", "text": "it broke", "files": []any{shot}}); res.Common.Code >= 300 {
		t.Fatal(why(res))
	}
	s.settle()
	for _, u := range []uint64{ana, bo, gus, vic} {
		if w := two.open(u, "m1", shot.ID); w.Code != 200 || w.Body.String() != pngHead+"pixels" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%d opens the file: %d %v", u, w.Code, w.Header())
		}
	}
	for who, u := range map[string]uint64{"nobody": 0, "a guest of no space": zed, "a member not in the space": cy} {
		base := one.base(max(u, 60))
		if u == cy {
			base = one.base(cy)
		}
		if w := one.send(u, httptest.NewRequest("GET", base+"m1/"+shot.ID, nil)); w.Code != 401 && w.Code != 404 {
			t.Errorf("%s opens the file: %d", who, w.Code)
		}
	}
	if w := two.send(ana, httptest.NewRequest("GET", nexusfiles.MemberPath+"own/m1/"+shot.ID, nil)); w.Code != 200 {
		t.Errorf("a member's own tenant by name: %d", w.Code)
	}
	if w := two.send(ana, httptest.NewRequest("GET", nexusfiles.MemberPath+"7/m1/"+shot.ID, nil)); w.Code != 404 {
		t.Errorf("another tenant's address: %d", w.Code)
	}
	log := one.must(gus, "sp-general", "app.log", "12:00 it broke")
	if w := one.open(gus, "m1", log.ID); w.Code != 404 {
		t.Errorf("a file the message does not hold: %d", w.Code)
	}

	// Who may not attach, and what may not be attached
	one.refused(vic, "sp-general", "a.png", pngHead, 403, "does not let you attach")
	one.refused(zed, "sp-general", "a.png", pngHead, 404, "no such channel")
	one.refused(gus, "nowhere", "a.png", pngHead, 404, "no such channel")
	one.refused(gus, "sp-general", "a.png", "<!DOCTYPE html><script>alert(1)</script>", 415, "cannot be attached")
	one.refused(gus, "sp-general", "a.txt", `<svg xmlns="x" onload="alert(1)"/>`, 415, "cannot be attached")
	one.refused(gus, "sp-general", "a.svg", "hello", 415, "cannot be attached")
	one.refused(gus, "sp-general", "a.zip", "PK\x03\x04aaaa", 415, "cannot be attached")
	one.refused(gus, "sp-general", "a.txt", "", 400, "is empty")
	one.refused(gus, "sp-general", "big.png", pngHead+strings.Repeat("x", nexusfiles.MaxFile), 413, "larger than 25 MB")
	{ // the owner takes attaching from writers here, and opening from viewers
		s.ok(ana, "space.setPermissions", "sp", map[string]any{"role": "writer", "permissions": map[string]any{"attach": false}})
		s.ok(ana, "space.setPermissions", "sp", map[string]any{"role": "viewer", "permissions": map[string]any{"openFiles": false}})
		s.settle()
	}
	one.refused(gus, "sp-general", "a.png", pngHead, 403, "does not let you attach")
	if w := one.open(vic, "m1", shot.ID); w.Code != 403 {
		t.Errorf("a viewer who may not open files: %d", w.Code)
	}
	if res := asGuest(gus, "message.post", "m2", map[string]any{"channel": "sp-general", "text": "", "files": []any{log}}); !strings.Contains(why(res), "does not let you attach") {
		t.Errorf("posting with a file: %s", why(res))
	}
	for _, r := range []string{"writer", "viewer"} {
		s.ok(ana, "space.setPermissions", "sp", map[string]any{"role": r, "reset": true})
	}
	s.settle()

	// A file goes only where it was uploaded for, ten to a message
	s.ok(ana, "channel.create", "side", map[string]any{"name": "side"})
	s.ok(bo, "channel.join", "side", nil)
	bos := one.must(bo, "sp-general", "b.txt", "from Bo")
	s.settle()
	s.refused(bo, "message.post", "m3", map[string]any{"channel": "side", "text": "x", "files": []any{bos}}, "another channel")
	many := make([]any, 11)
	for i := range many {
		many[i] = bos
	}
	s.refused(bo, "message.post", "m4", map[string]any{"channel": "sp-general", "text": "x", "files": many}, "at most 10 files")
	outside, err := s.data.Files.(*recordsfiles.Store).Put(t.Context(), 1, gus, "raw.html", "text/html", strings.NewReader("<html>"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res := asGuest(gus, "message.post", "m5", map[string]any{"channel": "sp-general", "text": "x", "files": []any{outside}}); !strings.Contains(why(res), "not uploaded for this channel") {
		t.Errorf("a guest's file from elsewhere: %s", why(res))
	}

	// The hour's limit is one count for every process, and says when
	if w := few.refused(gus, "sp-general", "c.txt", "third", 200, ""); w.Code != 200 {
		t.Fatal("the third file of the hour")
	}
	if w := few.refused(gus, "sp-general", "d.txt", "fourth", 429, "Try again in"); w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	small, none := 0, 0
	s.fileServer(nexusfiles.Settings{MB: &small}, now).refused(gus, "sp-general", "d.txt", "x", 413, "more than 0 MB")
	s.fileServer(nexusfiles.Settings{AllGB: &none}, now).refused(gus, "sp-general", "d.txt", "x", 413, "no room left")
	three = 0
	few.must(bo, "sp-general", "d.txt", "members are not counted")

	// An archived channel takes none
	s.ok(ana, "channel.create", "sp-old", map[string]any{"name": "old", "space": "sp"})
	until(t, "Gus in old", func() bool { return s.get(ana, nexus.EntityMember, "sp-old-60") != nil })
	s.ok(ana, "channel.archive", "sp-old", map[string]any{"archived": true})
	s.settle()
	one.refused(gus, "sp-old", "a.png", pngHead, 409, "archived")

	// The bytes no message holds go: a day after an upload never posted, a
	// week after its message was deleted; a posted file stays
	there := func(id string) bool {
		_, ok, err := s.data.Files.(*recordsfiles.Store).Uploader(t.Context(), 1, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	sweep := func(f *fileServer) int {
		n, err := f.d.Sweep(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if sweep(one) != 0 || !there(log.ID) {
		t.Error("swept too early")
	}
	ahead.Store(int64(25 * time.Hour))
	n, again := sweep(one), sweep(two)
	if n == 0 || again != 0 || there(log.ID) || !there(shot.ID) {
		t.Errorf("after a day: %d and %d swept, the log %v, the shot %v", n, again, there(log.ID), there(shot.ID))
	}
	if res := asGuest(gus, "message.delete", "m1", map[string]any{}); res.Common.Code >= 300 {
		t.Fatal(why(res))
	}
	s.settle()
	if w := one.open(ana, "m1", shot.ID); w.Code != 404 {
		t.Errorf("a deleted message's file opens: %d", w.Code)
	}
	ahead.Store(int64(6 * 24 * time.Hour))
	if sweep(two); !there(shot.ID) {
		t.Error("a deleted message's file went before its week")
	}
	ahead.Store(int64(8 * 24 * time.Hour))
	if sweep(one); there(shot.ID) {
		t.Error("a deleted message's file stayed past its week")
	}
	kv, err := s.srv.JS().KeyValue(t.Context(), "nexus_files_1")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"g.60", "guests"} {
		e, err := kv.Get(t.Context(), key)
		if err != nil || !strings.Contains(string(e.Value()), `"bytes":0`) {
			t.Errorf("%s after the sweep: %s %v", key, e.Value(), err)
		}
	}
}
