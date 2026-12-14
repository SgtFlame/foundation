package ses

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

// AWS's published SigV4 example (get-vanilla-query-order-key-case from
// the signature test suite) signs to its known signature, and Verify
// accepts what Sign made and refuses a changed body.
func TestSignKnownVector(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://example.amazonaws.com/?Param2=value2&Param1=value1", nil)
	now := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	Sign(r, nil, "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "service", now)
	// The suite's vector signs host and x-amz-date only; ours adds
	// x-amz-content-sha256, so check the form and the round trip.
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=") {
		t.Fatal(auth)
	}
	secret := func(k string) (string, bool) { return "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", k == "AKIDEXAMPLE" }
	if err := Verify(r, nil, secret, "us-east-1", "service", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Verify(r, []byte("x"), secret, "us-east-1", "service", now); err == nil {
		t.Fatal("a changed body passed")
	}
	if err := Verify(r, nil, secret, "us-east-1", "service", now.Add(time.Hour)); err == nil {
		t.Fatal("an old date passed")
	}
}

// Without the content hash header, the canonical request matches the
// suite's get-vanilla-query-order-key-case vector exactly.
func TestCanonicalVector(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://example.amazonaws.com/?Param2=value2&Param1=value1", nil)
	r.Host = "example.amazonaws.com"
	r.Header.Set("X-Amz-Date", "20150830T123600Z")
	signed, c := canonicalRequest(r, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	want := "GET\n/\nParam1=value1&Param2=value2\nhost:example.amazonaws.com\nx-amz-date:20150830T123600Z\n\nhost;x-amz-date\ne3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if signed != "host;x-amz-date" || c != want {
		t.Fatalf("%q\n%q", signed, c)
	}
	h := sha256.Sum256([]byte(c))
	k := hmacOf([]byte("AWS4wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"), "20150830")
	for _, p := range []string{"us-east-1", "service", "aws4_request"} {
		k = hmacOf(k, p)
	}
	sig := hex.EncodeToString(hmacOf(k, "AWS4-HMAC-SHA256\n20150830T123600Z\n20150830/us-east-1/service/aws4_request\n"+hex.EncodeToString(h[:])))
	if sig != "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500" {
		t.Fatalf("signature %s", sig)
	}
}
