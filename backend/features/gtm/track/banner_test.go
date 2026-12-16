package gtmtrack

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

// The banner's configuration (forge 62f-6): only while consent is needed
// and the banner is on; the text cut and the policy kept only as https;
// the served script cannot be ended by the text.
func TestBannerConfig(t *testing.T) {
	st := Settings{TrackingOn: true, TrackingConsent: true}
	if _, ok := Config("k", "https://a.test", st)["banner"]; ok {
		t.Fatal("a banner while it is off")
	}
	st.TrackingBanner = true
	b, _ := Config("k", "https://a.test", st)["banner"].(map[string]any)
	if b == nil || b["text"] != DefaultBannerText || b["policy"] != nil {
		t.Fatalf("the default banner: %v", b)
	}
	st.TrackingConsent = false
	if _, ok := Config("k", "https://a.test", st)["banner"]; ok {
		t.Fatal("a banner while no consent is needed")
	}
	st.TrackingConsent = true
	for _, bad := range []string{"javascript:alert(1)", "http://a.test/privacy", "//a.test/p", "https://"} {
		st.BannerPolicy = bad
		if b := st.Banner(); b["policy"] != nil {
			t.Errorf("policy %q kept", bad)
		}
	}
	st.BannerPolicy = "https://a.test/privacy"
	st.BannerText = "</script><script>alert(1)</script>" + strings.Repeat("x", 500)
	b = st.Banner()
	if b["policy"] != "https://a.test/privacy" || len([]rune(b["text"].(string))) != MaxBannerText {
		t.Fatalf("the banner: %v", b)
	}
	cfg, _ := json.Marshal(Config("k", "https://a.test", st))
	if strings.Contains(string(cfg), "<") || strings.Contains(string(cfg), ">") {
		t.Fatalf("the served config holds markup: %s", cfg)
	}
}

// The banner in a browser (forge 62f-6): nothing is sent before a choice;
// Accept sends the view and keeps _axc=1 and _axv; Decline keeps _axc=0
// and sends nothing; a reload after either shows no banner; the site's own
// axiom('consent', true) hides it. Needs node and Playwright; skipped
// without them.
func TestBannerInBrowser(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	if err := exec.Command("node", "-e", "require('playwright')").Run(); err != nil {
		t.Skip("no Playwright")
	}
	var hits atomic.Int32
	var base string
	mux := http.NewServeMux()
	mux.HandleFunc("/gtm.js", func(w http.ResponseWriter, r *http.Request) {
		st := Settings{TrackingOn: true, TrackingConsent: true, TrackingBanner: true, BannerText: "We keep a cookie <b>only</b> if you say so.", BannerPolicy: "https://example.test/privacy"}
		cfg, _ := json.Marshal(Config("k", base, st))
		w.Header().Set("Content-Type", "application/javascript")
		fmt.Fprint(w, strings.Replace(snippet, "__CONFIG__", string(cfg), 1))
	})
	mux.HandleFunc(CollectPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			hits.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/hits", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, hits.Load()) })
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		own := ""
		if r.URL.Query().Get("own") != "" {
			own = `<script>window.axiom=window.axiom||function(){(window.axiom.q=window.axiom.q||[]).push(arguments)};</script>`
		}
		fmt.Fprintf(w, `<!doctype html><html><body><h1>Page</h1>%s<script src="/gtm.js"></script></body></html>`, own)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL
	out, err := exec.Command("node", "testdata/banner.cjs", srv.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("the banner walk: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
