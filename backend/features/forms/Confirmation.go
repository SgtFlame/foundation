package forms

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Confirmation is what a form shows once its answers are in
// (formsForm.confirmation), and where it sends the visitor next, if
// anywhere (forge 45g).
type Confirmation struct {
	Message string `json:"message"`
	// Redirect is the page to go to: an https address, or a path on this
	// site; an address without a scheme is https.
	Redirect string `json:"redirect"`
	// Site is the name shown for it; its host when empty.
	Site string `json:"site"`
	// Seconds is how long the message stays first: DefaultRedirectSeconds
	// when left out, 0 to go at once.
	Seconds *float64 `json:"seconds"`
}

// The seconds a confirmation stays before its redirect.
const (
	DefaultRedirectSeconds = 5
	MaxRedirectSeconds     = 60
)

// Redirect is where a visitor goes after the confirmation.
type Redirect struct {
	URL     string `json:"url"`
	Site    string `json:"site"`
	Seconds int    `json:"seconds"`
}

// ConfirmationOf reads a form's confirmation field; anything unreadable is
// an empty one.
func ConfirmationOf(raw json.RawMessage) Confirmation {
	var c Confirmation
	if json.Unmarshal(raw, &c) != nil {
		// one wrong value does not cost the message
		c = Confirmation{}
		var m struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &m)
		c.Message = m.Message
	}
	return c
}

// bareHost is an address typed without its scheme, such as
// www.example.com/thanks.
var bareHost = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}([/?#].*)?$`)

// Next is the confirmation's redirect, or nil when it has none or its
// address is not one a form may send people to.
func (c Confirmation) Next() *Redirect {
	to := strings.TrimSpace(c.Redirect)
	if bareHost.MatchString(to) {
		to = "https://" + to
	}
	// a browser reads \ as /, so /\host would leave this site
	if to == "" || strings.Contains(to, `\`) {
		return nil
	}
	u, err := url.Parse(to)
	if err != nil || u.User != nil {
		return nil
	}
	path := u.Scheme == "" && u.Host == "" && strings.HasPrefix(to, "/")
	if !path && (u.Scheme != "https" || u.Hostname() == "") {
		return nil
	}
	r := &Redirect{URL: u.String(), Site: strings.TrimSpace(c.Site), Seconds: DefaultRedirectSeconds}
	if r.Site == "" {
		r.Site = strings.TrimPrefix(u.Hostname(), "www.")
	}
	if r.Site == "" {
		r.Site = "the next page"
	}
	if c.Seconds != nil {
		r.Seconds = int(math.Round(math.Max(0, math.Min(*c.Seconds, MaxRedirectSeconds))))
	}
	return r
}

// MaxSubmitText is the most characters the button that sends a form shows.
const MaxSubmitText = 40

// SubmitTextOf is the text of the button that sends a form
// (formsForm.submitText, forge 45h); empty is Send.
func SubmitTextOf(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return strings.Join(strings.Fields(s), " ")
}

// CheckSubmitText is what is wrong with a form's button text.
func CheckSubmitText(raw json.RawMessage) []Problem {
	if utf8.RuneCountInString(SubmitTextOf(raw)) <= MaxSubmitText {
		return nil
	}
	return []Problem{{Path: "submitText", Code: "too_long", Message: fmt.Sprintf("the button's text must be at most %d characters", MaxSubmitText)}}
}

// CheckSettings is what is wrong with the settings a form's record holds
// beside its definition: its button's text and its confirmation.
func CheckSettings(form map[string]json.RawMessage) []Problem {
	return append(CheckSubmitText(form["submitText"]), CheckConfirmation(form["confirmation"])...)
}

// CheckConfirmation is what is wrong with a form's confirmation.
func CheckConfirmation(raw json.RawMessage) []Problem {
	c := ConfirmationOf(raw)
	var out []Problem
	if strings.TrimSpace(c.Redirect) != "" && c.Next() == nil {
		out = append(out, Problem{Path: "confirmation.redirect", Code: "bad_redirect",
			Message: "the page to go to after submitting must be an https address, such as https://example.com/thanks, or a path on this site, such as /p/1/thanks"})
	}
	if c.Seconds != nil && (*c.Seconds < 0 || *c.Seconds > MaxRedirectSeconds) {
		out = append(out, Problem{Path: "confirmation.seconds", Code: "bad_seconds",
			Message: fmt.Sprintf("the seconds before going to the next page must be 0 to %d", MaxRedirectSeconds)})
	}
	return out
}
