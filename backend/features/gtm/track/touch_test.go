package gtmtrack

import "testing"

func TestParse(t *testing.T) {
	tc, ok := Parse("https://Example.com/p/1/spring?utm_source=newsletter&utm_medium=email&utm_campaign=spring#top", "https://www.google.com/search?q=secret")
	if !ok || tc.Host != "example.com" || tc.Path != "/p/1/spring" || tc.Source != "newsletter" || tc.UTMCampaign != "spring" {
		t.Fatalf("parsed %+v", tc)
	}
	if tc.Label != "newsletter / email / spring → /p/1/spring" || tc.Referrer != "https://www.google.com/search" || tc.RefHost != "google.com" {
		t.Fatalf("label/referrer %+v", tc)
	}
	if tc.URL != "https://Example.com/p/1/spring?utm_source=newsletter&utm_medium=email&utm_campaign=spring" {
		t.Fatalf("url %q", tc.URL)
	}
	tc, _ = Parse("https://example.com/", "https://example.com/pricing")
	if tc.Source != "direct" || tc.Label != "direct → /" || tc.RefHost != "" {
		t.Fatalf("direct %+v", tc)
	}
	tc, _ = Parse("https://example.com/a", "https://news.ycombinator.com/item?id=1")
	if tc.Source != "news.ycombinator.com" {
		t.Fatalf("referral %+v", tc)
	}
	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "/relative"} {
		if _, ok := Parse(bad, ""); ok {
			t.Fatalf("%q parsed", bad)
		}
	}
}

func TestAllowed(t *testing.T) {
	doms := "codeandcastles.com, https://www.trafno.ai/\n*.example.org"
	for host, want := range map[string]bool{
		"codeandcastles.com": true, "www.codeandcastles.com": true, "www.trafno.ai": true, "trafno.ai": false,
		"a.example.org": true, "example.org": true, "evilcodeandcastles.com": false, "axiom.test": true, "": false,
	} {
		if got := Allowed(host, "axiom.test", doms); got != want {
			t.Errorf("Allowed(%q) = %v", host, got)
		}
	}
}

func TestSiteKey(t *testing.T) {
	k := []byte("0123456789abcdef0123456789abcdef")
	key, err := SiteKey(k, 42)
	if err != nil {
		t.Fatal(err)
	}
	if tn, ok := TenantOfKey(key); !ok || tn != 42 || !CheckKey(k, 42, key) || CheckKey(k, 43, key) || CheckKey([]byte("other"), 42, key) {
		t.Fatalf("key %q", key)
	}
	if _, ok := TenantOfKey("s0.abc"); ok {
		t.Fatal("bad key read")
	}
	if !ValidVisitor("aB3_-aB3_-aB3_-aB3_-xy") || ValidVisitor("short") || ValidVisitor("has space in it here!") {
		t.Fatal("visitor ids")
	}
}
