// Package gtmtrack is first-party tracking for the Go to market app (forge
// 62f-2): the snippet /gtm.js that a tenant's landing pages carry and that
// outside sites paste, and its collection endpoint POST /gtm/c, which keeps
// page views as gtmTouch records written as the app. A visitor is a random
// id in a first-party cookie, never a fingerprint; a site that asks for
// consent gets no cookie and sends nothing before the visitor consents.
package gtmtrack

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A site key names a tenant's tracking: s<tenant>.<mac>. It is public (it
// sits in every page's snippet); the allowed domains decide where it works.
func mac(k []byte, tenant uint64) string {
	h := hmac.New(sha256.New, k)
	fmt.Fprintf(h, "site|%d", tenant)
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// SiteKey is a tenant's site key under k (the tenant's gtm signing key).
func SiteKey(k []byte, tenant uint64) (string, error) {
	if len(k) == 0 || tenant == 0 {
		return "", errors.New("a site key needs a key and a tenant")
	}
	return "s" + strconv.FormatUint(tenant, 10) + "." + mac(k, tenant), nil
}

// TenantOfKey reads the tenant a site key names, before its key is read.
func TenantOfKey(key string) (uint64, bool) {
	parts := strings.Split(key, ".")
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "s") || len(parts[1]) != 24 {
		return 0, false
	}
	t, err := strconv.ParseUint(parts[0][1:], 10, 64)
	return t, err == nil && t > 0
}

// CheckKey tells whether key is tenant's site key under k.
func CheckKey(k []byte, tenant uint64, key string) bool {
	want, err := SiteKey(k, tenant)
	return err == nil && hmac.Equal([]byte(want), []byte(key))
}

// ValidVisitor tells whether v may be a visitor id: what the snippet makes,
// 16 to 64 letters, digits, - or _.
func ValidVisitor(v string) bool {
	if len(v) < 16 || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
