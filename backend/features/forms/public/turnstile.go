package public

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TurnstileVerify is Cloudflare's siteverify endpoint, where a page's
// Turnstile token is checked with the tenant's secret key.
const TurnstileVerify = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// TurnstileScript is the widget's script, which a page asks Turnstile for
// only when its tenant set a key.
const TurnstileScript = "https://challenges.cloudflare.com/turnstile/v0/api.js"

// TurnstileField is where the widget puts its token in the form.
const TurnstileField = "cf-turnstile-response"

// verifyTurnstile asks Cloudflare whether a page's token is good, with the
// tenant's secret key. A token that cannot be checked (Cloudflare is down)
// counts as good: the built-in checks still run, and Turnstile is only an
// addition to them.
func verifyTurnstile(ctx context.Context, d Deps, secret, token, ip string) bool {
	if strings.TrimSpace(token) == "" || len(token) > 2048 {
		return false
	}
	endpoint := d.TurnstileURL
	if endpoint == "" {
		endpoint = TurnstileVerify
	}
	client := d.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	form := url.Values{"secret": {secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return true
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		log.Error(ctx, err, "forms: Turnstile could not be asked; the built-in checks decide")
		return true
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		log.With("status", res.StatusCode).Warn(ctx, "forms: Turnstile failed; the built-in checks decide")
		return true
	}
	var out struct {
		Success bool     `json:"success"`
		Codes   []string `json:"error-codes"`
	}
	if json.NewDecoder(res.Body).Decode(&out) != nil {
		return true
	}
	if !out.Success {
		for _, c := range out.Codes {
			// the tenant's key is wrong: say so to the operator, and let
			// the built-in checks decide rather than refuse everyone
			if c == "invalid-input-secret" || c == "missing-input-secret" {
				log.Warn(ctx, "forms: the tenant's Turnstile secret key is not valid")
				return true
			}
		}
	}
	return out.Success
}
