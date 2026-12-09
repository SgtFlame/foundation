// Package contracttest is the suite every social.publishing@1 type passes
// (forge 62h-2a): the Social test server here, Bluesky and Mastodon against
// their simulators in 62h-2b.
package contracttest

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/social"
)

// Caller calls one social.publishing operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the suite may use.
type Options struct {
	// Engage has people like a post twice and repost it once at the
	// network (the test server's engage); nil skips checking counts grow.
	Engage func(id string) error
	// NoImages skips the image step, for a recording without it.
	NoImages bool
	// Insights sets the account's followers for a day at the network (the
	// test server's insights); nil checks only the shape of what
	// account.insights gives (forge 66d-1).
	Insights func(day string, followers int) error
	// ImageRequired attaches an image to every post, for a network that
	// takes no post without one (Instagram, forge 66d-2); it implies the
	// image step.
	ImageRequired bool
	// NoDelete expects post.delete to be notSupported (Instagram's API
	// cannot delete media) and skips the delete steps.
	NoDelete bool
	// Key is the prefix of the keys the suite publishes under; "ct" when
	// empty. A real run passes a new one each time.
	Key string
}

// PNG is a 1×1 transparent PNG, the image the suite attaches.
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

type metricsResult struct {
	Metrics []social.Metrics `json:"metrics"`
	Missing []string         `json:"missing"`
}

func count(n *int) int {
	if n == nil {
		return -1
	}
	return *n
}

// Run runs the suite: check and account.check sign in and give the limits;
// account.insights checks its range and gives days within it;
// a post is keyed (the same key gives the same post); a text past the
// limit and too many images are invalid; images attach with their
// descriptions; metrics read back the counts, growing as people engage;
// delete is idempotent and a deleted post is missing from metrics.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	if o.Key == "" {
		o.Key = "ct"
	}
	must := func(op string, args any, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if into != nil {
			if err := json.Unmarshal(raw, into); err != nil {
				t.Fatalf("%s: %v in %s", op, err, raw)
			}
		}
	}
	must("check", map[string]any{}, nil)
	var acct social.Account
	must("account.check", map[string]any{}, &acct)
	if acct.Handle == "" || acct.MaxLength <= 0 || acct.MaxImages <= 0 {
		t.Fatalf("account.check gave %+v", acct)
	}

	// Insights: a range is checked, the days given are among those asked
	// for, and unsupported names only known counts.
	day := func(back int) string { return time.Now().UTC().AddDate(0, 0, -back).Format(time.DateOnly) }
	if _, err := call("account.insights", map[string]any{"from": day(0), "until": day(1)}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("account.insights with until before from: %v, want invalid", err)
	}
	if _, err := call("account.insights", map[string]any{"from": day(social.MaxInsightDays), "until": day(0)}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("account.insights over %d days: %v, want invalid", social.MaxInsightDays, err)
	}
	if o.Insights != nil {
		if err := o.Insights(day(1), 1234); err != nil {
			t.Fatal(err)
		}
	}
	var ins social.Insights
	must("account.insights", map[string]any{"from": day(6), "until": day(0)}, &ins)
	for _, d := range ins.Days {
		if d.Day < day(6) || d.Day > day(0) {
			t.Fatalf("account.insights gave %s outside the days asked for", d.Day)
		}
	}
	for _, u := range ins.Unsupported {
		if !slices.Contains(social.InsightFields, u) {
			t.Fatalf("account.insights says %q is unsupported, which is no count", u)
		}
	}
	if o.Insights != nil {
		found := false
		for _, d := range ins.Days {
			if d.Day == day(1) && d.Followers != nil && *d.Followers == 1234 {
				found = true
			}
		}
		if !found {
			t.Fatalf("account.insights did not give the day set: %+v", ins)
		}
	}

	img := map[string]any{"name": "dot.png", "contentType": "image/png", "data": PNG, "alt": "A dot"}
	first := map[string]any{"key": o.Key + "-1", "text": "Hello from the contract suite #axiom"}
	if o.ImageRequired {
		if _, err := call("post.create", map[string]any{"key": o.Key + "-bare", "text": "No picture"}); Code(err) != connectors.CodeInvalid {
			t.Fatalf("a post without an image: %v, want invalid", err)
		}
		first["images"] = []any{img}
	}

	// Keyed: the same key twice is one post.
	var p1, again social.Post
	must("post.create", first, &p1)
	if p1.ID == "" || p1.URL == "" || p1.Posted == "" || p1.Text != "Hello from the contract suite #axiom" {
		t.Fatalf("post.create gave %+v", p1)
	}
	must("post.create", first, &again)
	if again.ID != p1.ID {
		t.Fatalf("the same key published twice: %s and %s", p1.ID, again.ID)
	}

	// Limits.
	if _, err := call("post.create", map[string]any{"key": o.Key + "-long", "text": strings.Repeat("a", acct.MaxLength+1)}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("a text past %d characters: %v, want invalid", acct.MaxLength, err)
	}
	if !o.NoImages || o.ImageRequired {
		many := make([]any, acct.MaxImages+1)
		for i := range many {
			many[i] = img
		}
		if _, err := call("post.create", map[string]any{"key": o.Key + "-many", "text": "too many", "images": many}); Code(err) != connectors.CodeInvalid {
			t.Fatalf("%d images: %v, want invalid", len(many), err)
		}
		var withImage social.Post
		must("post.create", map[string]any{"key": o.Key + "-img", "text": "With a picture", "images": []any{img}}, &withImage)
		if len(withImage.Images) != 1 || withImage.Images[0].Alt != "A dot" {
			t.Fatalf("the image did not attach with its description: %+v", withImage.Images)
		}
	}

	// Metrics.
	var m metricsResult
	must("post.metrics", map[string]any{"ids": []string{p1.ID}}, &m)
	if len(m.Metrics) != 1 || m.Metrics[0].ID != p1.ID || m.Metrics[0].At == "" {
		t.Fatalf("post.metrics gave %+v", m)
	}
	if o.Engage != nil {
		likes, reposts := count(m.Metrics[0].Likes), count(m.Metrics[0].Reposts)
		if err := o.Engage(p1.ID); err != nil {
			t.Fatal(err)
		}
		var after metricsResult
		must("post.metrics", map[string]any{"ids": []string{p1.ID}}, &after)
		if len(after.Metrics) != 1 || count(after.Metrics[0].Likes) != likes+2 || count(after.Metrics[0].Reposts) != reposts+1 {
			t.Fatalf("after two likes and a repost: %+v, before %d likes and %d reposts", after, likes, reposts)
		}
	}
	if _, err := call("post.metrics", map[string]any{"ids": []string{}}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("post.metrics with no ids: %v, want invalid", err)
	}

	// Delete, twice; then it is missing.
	if o.NoDelete {
		if _, err := call("post.delete", map[string]any{"id": p1.ID}); Code(err) != connectors.CodeNotSupported {
			t.Fatalf("post.delete: %v, want notSupported", err)
		}
		return
	}
	var del struct{ Deleted bool }
	m = metricsResult{}
	must("post.delete", map[string]any{"id": p1.ID}, &del)
	if !del.Deleted {
		t.Fatal("post.delete deleted nothing")
	}
	must("post.delete", map[string]any{"id": p1.ID}, &del)
	if del.Deleted {
		t.Fatal("deleting twice deleted twice")
	}
	m = metricsResult{}
	must("post.metrics", map[string]any{"ids": []string{p1.ID}}, &m)
	if len(m.Metrics) != 0 || len(m.Missing) != 1 || m.Missing[0] != p1.ID {
		t.Fatalf("a deleted post's metrics: %+v", m)
	}
}
