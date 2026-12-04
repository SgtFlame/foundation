package contracttest

import (
	"strings"
	"sync"
)

// Script holds what a stub answers next and the last request it saw;
// stubs embed it and only translate their API's wire format.
type Script struct {
	mu     sync.Mutex
	next   Reply
	status int
	msg    string
	seen   Seen
	n      int
}

func (s *Script) Reply(r Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next, s.status, s.msg = r, 0, ""
}

func (s *Script) Fail(status int, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.msg = status, message
}

func (s *Script) Seen() Seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

// Take records a request and gives the answer to send: a reply, or a
// failure's status and message (status 0 when it is a reply). n numbers
// the request, for the stub's call IDs.
func (s *Script) Take(seen Seen) (r Reply, status int, msg string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = seen
	s.n++
	return s.next, s.status, s.msg, s.n
}

// Pieces splits a reply's text into word-sized deltas, so a stream sends
// several.
func Pieces(text string) []string {
	var out []string
	for _, w := range strings.SplitAfter(text, " ") {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

// RequiredHint is the system text a provider adds when its model refuses a
// forced tool choice; a stub reads it as required.
const RequiredHint = "Answer by calling one of the tools."

// Requests is how many requests the stub has answered or refused.
func (s *Script) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}
