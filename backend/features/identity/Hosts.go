package identity

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
)

// Guest hosts (forge 68b-1): the hosts where guests sign in, such as
// chat.tryaxiomai.com, from the identity.guest settings. Each host has one
// kind of session: guests sign in only on a guest host and members never
// there. Until SetGuestHosts is called there are none.
var guestHosts atomic.Pointer[func(context.Context) []string]

// SetGuestHosts sets where the guest hosts are read from (the wiring, from
// the identity.guest section).
func SetGuestHosts(f func(context.Context) []string) {
	if f == nil {
		guestHosts.Store(nil)
		return
	}
	guestHosts.Store(&f)
}

// GuestHosts are the guest hosts, lower case, the first being where links
// point.
func GuestHosts(ctx context.Context) []string {
	f := guestHosts.Load()
	if f == nil {
		return nil
	}
	var out []string
	for _, h := range (*f)(ctx) {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// HostOf is the host a request was made to, without its port: the one
// nginx forwards in X-Forwarded-Host, else Host.
func HostOf(r *http.Request) string {
	h := r.Header.Get("X-Forwarded-Host")
	if i := strings.IndexByte(h, ','); i >= 0 {
		h = h[:i]
	}
	if h = strings.TrimSpace(h); h == "" {
		h = r.Host
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.TrimSpace(h))
}

// OnGuestHost tells whether r was made to a guest host.
func OnGuestHost(r *http.Request) bool {
	host := HostOf(r)
	for _, h := range GuestHosts(r.Context()) {
		if h == host {
			return true
		}
	}
	return false
}
