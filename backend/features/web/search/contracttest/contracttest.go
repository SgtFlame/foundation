// Package contracttest is the suite every web.search@1 type passes (forge
// 67a): the Web search test server, and each provider against its
// simulator.
package contracttest

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/web/search"
)

// Caller calls one web.search operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the index under test holds. The suite reads only.
type Options struct {
	// Query finds at least two pages, some of them on Site and some not,
	// some published on or after Since.
	Query, Site, Since string
	// Similar is a page similar finds others like, when the type supports
	// it.
	Similar string
	// Supports is what the type claims beyond words and a limit (its
	// search.Profile's): a filter claimed must be applied, one not claimed
	// may answer notSupported.
	Supports []string
}

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: a search gives complete results within its limit
// with the provider and a search id; contents none, highlights and text
// give what they say; sites and excludeSites keep to and away from Site;
// since keeps to later pages; recency and category are applied or
// refused; an empty query, an unknown recency or category, since after
// until and a bad address are invalid; similar never gives the page
// itself.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	claims := map[string]bool{}
	for _, s := range o.Supports {
		claims[s] = true
	}
	// get runs a search; false when the type refused a filter it does not
	// claim.
	get := func(op string, args map[string]any, claim string) (search.Results, bool) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			if Code(err) == connectors.CodeNotSupported && claim != "" && !claims[claim] {
				return search.Results{}, false
			}
			t.Fatalf("%s %v: %v", op, args, err)
		}
		var r search.Results
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatalf("%s: the result does not read: %v (%s)", op, err, raw)
		}
		if r.Provider == "" || r.SearchID == "" || r.Results == nil {
			t.Fatalf("%s %v: no provider, search id or results list: %s", op, args, raw)
		}
		limit := search.DefaultLimit
		if l, ok := args["limit"].(int); ok {
			limit = l
		}
		for _, x := range r.Results {
			if x.URL == "" || x.Title == "" || x.Site == "" || search.SiteOf(x.URL) == "" || !search.OnSite(x.URL, x.Site) {
				t.Fatalf("%s: an incomplete result: %+v", op, x)
			}
			if x.Published != "" {
				if _, err := time.Parse(time.RFC3339, x.Published); err != nil {
					t.Fatalf("published %q: %v", x.Published, err)
				}
			}
			if len(x.Text) > search.MaxText {
				t.Fatalf("a text of %d bytes", len(x.Text))
			}
		}
		if len(r.Results) > limit {
			t.Fatalf("%s %v: %d results past the limit %d", op, args, len(r.Results), limit)
		}
		return r, true
	}
	refused := func(op string, args map[string]any, code string) {
		t.Helper()
		if _, err := call(op, args); Code(err) != code {
			t.Fatalf("%s %v: want %s, got %v", op, args, code, err)
		}
	}

	r, _ := get("search", map[string]any{"query": o.Query, "limit": 2}, "")
	if len(r.Results) != 2 {
		t.Fatalf("search %q limit 2 gave %d results", o.Query, len(r.Results))
	}
	r, _ = get("search", map[string]any{"query": o.Query}, "")
	hl := false
	for _, x := range r.Results {
		hl = hl || len(x.Highlights) > 0
		if x.Text != "" {
			t.Fatalf("highlights gave text: %+v", x)
		}
	}
	if !hl {
		t.Fatalf("search %q gave no highlights by default", o.Query)
	}
	r, _ = get("search", map[string]any{"query": o.Query, "contents": "none"}, "")
	for _, x := range r.Results {
		if x.Text != "" || len(x.Highlights) > 0 {
			t.Fatalf("contents none gave contents: %+v", x)
		}
	}
	if r, ok := get("search", map[string]any{"query": o.Query, "contents": "text"}, search.SupportsText); ok {
		text := false
		for _, x := range r.Results {
			text = text || x.Text != ""
		}
		if !text {
			t.Fatalf("contents text gave no text")
		}
	}

	if r, ok := get("search", map[string]any{"query": o.Query, "sites": []string{o.Site}}, search.SupportsSites); ok {
		if len(r.Results) == 0 {
			t.Fatalf("search %q on %s found nothing", o.Query, o.Site)
		}
		for _, x := range r.Results {
			if !search.OnSite(x.URL, o.Site) {
				t.Fatalf("sites [%s] gave %s", o.Site, x.URL)
			}
		}
	}
	if r, ok := get("search", map[string]any{"query": o.Query, "excludeSites": []string{"www." + o.Site}}, search.SupportsSites); ok {
		if len(r.Results) == 0 {
			t.Fatalf("search %q off %s found nothing", o.Query, o.Site)
		}
		for _, x := range r.Results {
			if search.OnSite(x.URL, o.Site) {
				t.Fatalf("excludeSites [%s] gave %s", o.Site, x.URL)
			}
		}
	}
	if r, ok := get("search", map[string]any{"query": o.Query, "since": o.Since}, search.SupportsDates); ok {
		since, _ := search.Date("since", o.Since)
		if len(r.Results) == 0 {
			t.Fatalf("search %q since %s found nothing", o.Query, o.Since)
		}
		for _, x := range r.Results {
			at, _ := time.Parse(time.RFC3339, x.Published)
			if x.Published != "" && at.Before(since) {
				t.Fatalf("since %s gave %s published %s", o.Since, x.URL, x.Published)
			}
		}
	}
	get("search", map[string]any{"query": o.Query, "recency": "year"}, search.SupportsRecency)
	get("search", map[string]any{"query": o.Query, "category": "news"}, search.SupportsCategory)
	get("search", map[string]any{"query": o.Query, "lang": "en"}, search.SupportsLang)

	refused("search", map[string]any{"query": "  "}, connectors.CodeInvalid)
	refused("search", map[string]any{"query": o.Query, "recency": "fortnight"}, connectors.CodeInvalid)
	refused("search", map[string]any{"query": o.Query, "category": "recipes"}, connectors.CodeInvalid)
	refused("search", map[string]any{"query": o.Query, "since": "2026-12-01", "until": "2026-11-01"}, connectors.CodeInvalid)
	refused("search", map[string]any{"query": o.Query, "since": "last week"}, connectors.CodeInvalid)

	if !claims[search.SupportsSimilar] {
		if _, err := call("similar", map[string]any{"url": o.Similar}); err != nil && Code(err) != connectors.CodeNotSupported {
			t.Fatalf("similar: %v", err)
		}
		return
	}
	refused("similar", map[string]any{"url": "not a page"}, connectors.CodeInvalid)
	r, _ = get("similar", map[string]any{"url": o.Similar, "limit": 3}, search.SupportsSimilar)
	if len(r.Results) == 0 {
		t.Fatalf("similar %s found nothing", o.Similar)
	}
	for _, x := range r.Results {
		if strings.TrimRight(x.URL, "/") == strings.TrimRight(o.Similar, "/") {
			t.Fatalf("similar gave the page itself")
		}
	}
}
