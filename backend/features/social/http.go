package social

import (
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features/connectors"
)

// StatusError turns a network's HTTP failure into the contract's error:
// 401 and 403 auth, 404 notFound, 400 and 422 invalid, 429 rateLimited
// with its Retry-After, anything else unavailable.
func StatusError(status int, retryAfter, msg string) *connectors.Error {
	var e *connectors.Error
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		e = connectors.Errorf(connectors.CodeAuth, "the network refused the account: %s", msg)
	case status == http.StatusNotFound:
		e = connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusRequestEntityTooLarge:
		e = connectors.Errorf(connectors.CodeInvalid, "the network refused it: %s", msg)
	case status == http.StatusTooManyRequests:
		e = connectors.Errorf(connectors.CodeRateLimited, "the network asks to slow down: %s", msg)
		if s, err := strconv.Atoi(retryAfter); err == nil && s > 0 {
			e.RetryAfterMs = int64(s) * 1000
		} else if t, err := http.ParseTime(retryAfter); err == nil {
			e.RetryAfterMs = max(time.Until(t).Milliseconds(), 1000)
		}
	default:
		e = connectors.Errorf(connectors.CodeUnavailable, "the network failed (%d): %s", status, msg)
	}
	return e
}

// CheckImages refuses more images than max, a type the networks do not
// take and an image past maxBytes, before anything is uploaded.
func CheckImages(images []Image, maxImages int, maxBytes int, decode func(string) ([]byte, error)) ([][]byte, error) {
	if len(images) > maxImages {
		return nil, connectors.Errorf(connectors.CodeInvalid, "a post may carry at most %d images, not %d", maxImages, len(images))
	}
	out := make([][]byte, len(images))
	for i, im := range images {
		switch im.ContentType {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
		default:
			return nil, connectors.Errorf(connectors.CodeInvalid, "image %d is %q; the network takes PNG, JPEG, GIF or WebP", i+1, im.ContentType)
		}
		b, err := decode(im.Data)
		if err != nil || len(b) == 0 {
			return nil, connectors.Errorf(connectors.CodeInvalid, "image %d is not base64 content", i+1)
		}
		if maxBytes > 0 && len(b) > maxBytes {
			return nil, connectors.Errorf(connectors.CodeInvalid, "image %d is %d bytes; the network takes at most %d", i+1, len(b), maxBytes)
		}
		out[i] = b
	}
	return out, nil
}

// Length is a text's length in characters (code points).
func Length(s string) int { return utf8.RuneCountInString(s) }
