package ads

import (
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/decimal"
)

// StatusError maps an ad network's HTTP refusal to the contract's error:
// 401 and 403 auth (not retried), 404 notFound, 400 invalid, 429
// rateLimited (with Retry-After), anything else unavailable.
func StatusError(status int, retryAfter, msg string) *connectors.Error {
	var e *connectors.Error
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		e = connectors.Errorf(connectors.CodeAuth, "the ad network refused the account: %s", msg).NotRetryable()
	case status == http.StatusNotFound:
		e = connectors.Errorf(connectors.CodeNotFound, "%s", msg)
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		e = connectors.Errorf(connectors.CodeInvalid, "the ad network refused it: %s", msg)
	case status == http.StatusTooManyRequests:
		e = connectors.Errorf(connectors.CodeRateLimited, "the ad network asks to slow down: %s", msg)
		if s, err := strconv.Atoi(retryAfter); err == nil && s > 0 {
			e.RetryAfterMs = int64(s) * 1000
		} else if t, err := http.ParseTime(retryAfter); err == nil {
			e.RetryAfterMs = max(time.Until(t).Milliseconds(), 1000)
		}
	default:
		e = connectors.Errorf(connectors.CodeUnavailable, "the ad network failed (%d): %s", status, msg)
	}
	return e
}

// Amount writes a decimal string the network gave (spend "42.5", cost
// "0.0") as the contract's: exact, at least two digits after the point.
// It returns "" for what is not a decimal.
func Amount(v string) string {
	r, err := decimal.Parse(strings.TrimSpace(v))
	if err != nil {
		return ""
	}
	return decimal.Text(r, 2)
}

// Micros writes an amount in millionths (Google's cost_micros) as the
// contract's decimal string; "" for what is not an integer.
func Micros(v string) string {
	n, ok := new(big.Int).SetString(strings.TrimSpace(v), 10)
	if !ok {
		return ""
	}
	return decimal.Text(new(big.Rat).SetFrac(n, big.NewInt(1_000_000)), 2)
}

// Positive tells whether a contract amount is more than zero.
func Positive(amount string) bool {
	r, err := decimal.Parse(amount)
	return err == nil && r.Sign() > 0
}

// Status maps a network's campaign status word to the contract's: active,
// paused, ended or removed (lower case, as given, when it is none of the
// usual words).
func Status(s string) string {
	switch strings.ToUpper(s) {
	case "ENABLED", "ACTIVE", "IN_PROCESS", "WITH_ISSUES", "CAMPAIGN_PAUSED_BY_SYSTEM":
		return "active"
	case "PAUSED", "DRAFT", "PENDING_REVIEW", "ADSET_PAUSED", "CAMPAIGN_PAUSED":
		return "paused"
	case "ENDED", "COMPLETED", "ARCHIVED":
		return "ended"
	case "REMOVED", "DELETED", "CANCELED", "CANCELLED", "PENDING_DELETION":
		return "removed"
	}
	return strings.ToLower(s)
}

// Int reads a count a network gave as a number or a string; nil when it
// gave none.
func Int(v any) *int {
	switch x := v.(type) {
	case float64:
		n := int(x + 0.5)
		return &n
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			n := int(f + 0.5)
			return &n
		}
	case int:
		return &x
	}
	return nil
}
