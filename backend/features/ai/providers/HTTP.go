package providers

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
)

// FromStatus is a provider's HTTP failure as an *Error (forge 64f-1): a
// refusal for load (429, 503, Anthropic's 529) is Busy, a refused key
// (401, 403) is the server's problem (503), the caller's own mistakes keep
// their status, and anything else is a bad gateway.
func FromStatus(vendor string, status int, message string) *Error {
	msg := vendor + ": " + message
	switch status {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, 529:
		code := uint16(status)
		if status == 529 {
			code = http.StatusServiceUnavailable
		}
		return &Error{Code: code, Message: msg, Busy: true}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Code: http.StatusServiceUnavailable, Message: msg}
	case http.StatusBadRequest, http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return &Error{Code: uint16(status), Message: msg}
	}
	return &Error{Code: http.StatusBadGateway, Message: msg}
}

// FromTransport is a failure to reach a provider at all: a cancelled or
// timed out call is 504, anything else 502.
func FromTransport(vendor string, err error) *Error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: http.StatusGatewayTimeout, Message: vendor + ": " + err.Error()}
	}
	return &Error{Code: http.StatusBadGateway, Message: vendor + ": " + err.Error()}
}

// ReadSSE reads a Server-Sent Events stream, calling fn with each event's
// name (empty when it has none) and its data lines joined by newlines. It
// stops at the end of the stream or when fn returns an error.
func ReadSSE(r io.Reader, fn func(event, data string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var event string
	var data bytes.Buffer
	flush := func() error {
		if data.Len() == 0 {
			event = ""
			return nil
		}
		d := strings.TrimSuffix(data.String(), "\n")
		e := event
		data.Reset()
		event = ""
		return fn(e, d)
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			data.WriteByte('\n')
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return flush()
}

// Debugging reports whether the call's Meta asks for its details to be
// logged (the chat section's debug switch).
func Debugging(ctx context.Context) bool {
	_, meta, ok := features.CallFrom(ctx)
	return ok && meta.Debug
}
