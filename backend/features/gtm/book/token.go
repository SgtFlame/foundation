// Package gtmbook serves booking pages at /book/<token> (forge 62g-2): a
// visitor opens a page's link without an account, sees the free times in
// their own time zone, answers the page's questions and books one; their
// confirmation carries a cancel link, /book/<token>/c/<booking>.<secret>.
// The page token is signed for one booking page of one tenant with the
// tenant's Go to market key (gtmprefs.Key) and does not expire: it is the
// page's public address until the page is paused. Everything runs as the
// Go to market app: the free times through its gtm.bookingSlots tool, a
// booking through gtm.booking.make, a cancellation through
// gtm.booking.cancel with the booking's secret.
package gtmbook

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

// Path is where booking pages are served; a page's link is Path + token.
const Path = "/book/"

// validID is a record id a token may name: letters, digits, - and _.
func validID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func mac(k []byte, tenant uint64, page string) string {
	h := hmac.New(sha256.New, k)
	h.Write([]byte("book|" + strconv.FormatUint(tenant, 10) + "|" + page))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18])
}

// Make is a booking page's token: b<tenant>.<page>.<mac>.
func Make(k []byte, tenant uint64, page string) (string, error) {
	if len(k) == 0 || !validID(page) {
		return "", errors.New("a token needs a key and a page id")
	}
	return "b" + strconv.FormatUint(tenant, 10) + "." + page + "." + mac(k, tenant, page), nil
}

// TenantOf reads the tenant a token names, before its key is read.
func TenantOf(token string) (uint64, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "b") {
		return 0, false
	}
	t, err := strconv.ParseUint(parts[0][1:], 10, 64)
	return t, err == nil && t > 0
}

// Parse checks a token with the tenant's key and gives its page.
func Parse(k []byte, token string) (tenant uint64, page string, err error) {
	parts := strings.Split(token, ".")
	t, ok := TenantOf(token)
	if !ok || !validID(parts[1]) {
		return 0, "", errors.New("not a booking link")
	}
	if !hmac.Equal([]byte(parts[2]), []byte(mac(k, t, parts[1]))) {
		return 0, "", errors.New("not a booking link")
	}
	return t, parts[1], nil
}

// Secret is a new booking's cancel secret, 24 random bytes.
func Secret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
