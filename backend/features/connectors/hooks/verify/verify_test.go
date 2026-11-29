package verify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// Every scheme accepts what it signed, and refuses another body, another
// secret, a missing header and (where it signs a time) an old one.
func TestSchemes(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	body := []byte(`{"id":"evt_1","type":"invoice.paid"}`)
	for _, scheme := range []string{Stripe, GitHub, StandardWebhooks, HMACSHA256, Slack} {
		secret := "s3cret"
		if scheme == StandardWebhooks {
			secret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("a key of some length"))
		}
		h := Sign(scheme, secret, body, now)
		if err := Verify(scheme, secret, h, body, now.Add(time.Minute)); err != nil {
			t.Errorf("%s refused its own signature: %v", scheme, err)
		}
		if err := Verify(scheme, secret, h, []byte(`{"id":"evt_2"}`), now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s took another body: %v", scheme, err)
		}
		if err := Verify(scheme, "other", h, body, now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s took another secret: %v", scheme, err)
		}
		if err := Verify(scheme, secret, http.Header{}, body, now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s took no signature: %v", scheme, err)
		}
		if err := Verify(scheme, "", h, body, now); !errors.Is(err, ErrSignature) {
			t.Errorf("%s took no secret: %v", scheme, err)
		}
		late := Verify(scheme, secret, h, body, now.Add(6*time.Minute))
		if scheme == GitHub {
			if late != nil {
				t.Errorf("github signs no time but refused a late delivery: %v", late)
			}
		} else if !errors.Is(late, ErrExpired) {
			t.Errorf("%s took a signature six minutes old: %v", scheme, late)
		}
	}
}

// The signatures are the services' own: computed here by their documented
// recipes, independent of Sign.
func TestDocumentedRecipes(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"ok":true}`)
	hm := func(key []byte, msg string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(msg))
		return m.Sum(nil)
	}
	// Stripe: with a second, stale v1 while the secret rolls
	h := http.Header{}
	h.Set(StripeHeader, "t="+ts+",v1=00ff,v1="+hex.EncodeToString(hm([]byte("whsec_abc"), ts+"."+string(body))))
	if err := Verify(Stripe, "whsec_abc", h, body, now); err != nil {
		t.Errorf("stripe: %v", err)
	}
	// GitHub
	h = http.Header{}
	h.Set(GitHubHeader, "sha256="+hex.EncodeToString(hm([]byte("gh"), string(body))))
	if err := Verify(GitHub, "gh", h, body, now); err != nil {
		t.Errorf("github: %v", err)
	}
	// Standard Webhooks, with two signatures, the second the right one
	key := []byte("0123456789abcdef")
	h = http.Header{}
	h.Set(WebhookID, "msg_1")
	h.Set(WebhookTime, ts)
	h.Set(WebhookSig, "v1,AAAA v1,"+base64.StdEncoding.EncodeToString(hm(key, "msg_1."+ts+"."+string(body))))
	if err := Verify(StandardWebhooks, "whsec_"+base64.StdEncoding.EncodeToString(key), h, body, now); err != nil {
		t.Errorf("standard webhooks: %v", err)
	}
	// Slack: v0= and the HMAC of "v0:<ts>:<body>"
	h = http.Header{}
	h.Set(SlackTimestamp, ts)
	h.Set(SlackSignature, "v0="+hex.EncodeToString(hm([]byte("8f742231b10e8888abcd99yyyzzz85a5"), "v0:"+ts+":"+string(body))))
	if err := Verify(Slack, "8f742231b10e8888abcd99yyyzzz85a5", h, body, now); err != nil {
		t.Errorf("slack: %v", err)
	}
	// The generic scheme without a timestamp
	h = http.Header{}
	h.Set(SignatureHeader, "sha256="+hex.EncodeToString(hm([]byte("k"), string(body))))
	if err := Verify(HMACSHA256, "k", h, body, now.Add(time.Hour)); err != nil {
		t.Errorf("hmac-sha256: %v", err)
	}
}

// A Google channel's ping is taken with the channel's token and refused
// with another or none; it signs neither body nor time (forge 28j).
func TestGoogleChannel(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	h := Sign(GoogleChannel, "chan-token", nil, now)
	if h.Get("X-Goog-Channel-Token") != "chan-token" {
		t.Fatalf("headers: %v", h)
	}
	if err := Verify(GoogleChannel, "chan-token", h, nil, now.Add(time.Hour)); err != nil {
		t.Fatalf("its own token: %v", err)
	}
	if err := Verify(GoogleChannel, "other", h, nil, now); !errors.Is(err, ErrSignature) {
		t.Fatalf("another token: %v", err)
	}
	if err := Verify(GoogleChannel, "chan-token", http.Header{}, nil, now); !errors.Is(err, ErrSignature) {
		t.Fatalf("no token: %v", err)
	}
	if err := Verify(GoogleChannel, "", h, nil, now); !errors.Is(err, ErrSignature) {
		t.Fatalf("no secret: %v", err)
	}
}

func TestGraphClientState(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	two := []byte(`{"value":[{"clientState":"s3cret","changeType":"updated"},{"clientState":"s3cret","changeType":"deleted"}]}`)
	if err := Verify(GraphClientState, "s3cret", http.Header{}, two, now); err != nil {
		t.Fatalf("its own state: %v", err)
	}
	for name, body := range map[string]string{
		"one wrong":   `{"value":[{"clientState":"s3cret"},{"clientState":"other"}]}`,
		"missing":     `{"value":[{"changeType":"updated"}]}`,
		"empty list":  `{"value":[]}`,
		"not json":    `validationToken`,
		"not a value": `{"clientState":"s3cret"}`,
	} {
		if err := Verify(GraphClientState, "s3cret", http.Header{}, []byte(body), now); !errors.Is(err, ErrSignature) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := Verify(GraphClientState, "", http.Header{}, GraphBody("", nil), now); !errors.Is(err, ErrSignature) {
		t.Fatalf("no secret: %v", err)
	}
}
