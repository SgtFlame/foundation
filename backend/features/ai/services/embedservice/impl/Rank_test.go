package impl

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
)

// topics embeds a text as how much it is about money and about mail.
type topics struct{ texts []string }

func (*topics) EmbedModel() embedservice.ModelInfo {
	return embedservice.ModelInfo{Model: "topics", Dimensions: 2, MaxBatch: 100}
}

func (p *topics) Embed(_ context.Context, in embedservice.EmbedInput) (embedservice.EmbedOutput, error) {
	var out embedservice.EmbedOutput
	for _, t := range in.Texts {
		p.texts = append(p.texts, t)
		v := []float32{0.1, 0.1}
		for _, w := range []string{"invoice", "bill", "money"} {
			v[0] += float32(strings.Count(t, w))
		}
		for _, w := range []string{"mail", "letter"} {
			v[1] += float32(strings.Count(t, w))
		}
		n := float32(math.Hypot(float64(v[0]), float64(v[1])))
		out.Vectors = append(out.Vectors, []float32{v[0] / n, v[1] / n})
	}
	return out, nil
}

func user(tenant uint64) features.ServiceArgs {
	return features.ServiceArgs{Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: tenant}}
}

var things = []embedservice.RankItem{{ID: "a", Text: "Sorts letters"}, {ID: "b", Text: "Chases an unpaid invoice"}, {ID: "c", Text: " "}, {ID: "d", Text: "Chases an unpaid invoice"}}

func TestRankFindsByMeaning(t *testing.T) {
	s := newService(WithProvider(&topics{}))
	resp := s.Rank(embedservice.RankArgs{ServiceArgs: user(1), Query: "money", Items: things})
	if resp.Common.Code != http.StatusOK {
		t.Fatalf("%d %s", resp.Common.Code, resp.Common.Message)
	}
	if got := fmt.Sprint(ids(resp)); got != "[b d]" {
		t.Fatalf("matches %s, want the two about money and nothing far behind them", got)
	}
	if got := ids(s.Rank(embedservice.RankArgs{ServiceArgs: user(1), Query: "money", Items: things, Limit: 1})); len(got) != 1 {
		t.Fatalf("limit 1 gave %v", got)
	}
}

func TestRankEmbedsAnItemOnce(t *testing.T) {
	p := &topics{}
	s := newService(WithProvider(p))
	s.Rank(embedservice.RankArgs{ServiceArgs: user(1), Query: "money", Items: things})
	if len(p.texts) != 3 {
		t.Fatalf("embedded %q, want the query and each text once", p.texts)
	}
	s.Rank(embedservice.RankArgs{ServiceArgs: user(1), Query: "mail", Items: things})
	if len(p.texts) != 4 {
		t.Fatalf("embedded %q, want only the new query more", p.texts)
	}
	// Another tenant's list is its own
	s.Rank(embedservice.RankArgs{ServiceArgs: user(2), Query: "mail", Items: things})
	if len(p.texts) != 7 {
		t.Fatalf("embedded %d texts, want the other tenant's embedded for it", len(p.texts))
	}
}

func TestRankRefusals(t *testing.T) {
	s := newService(WithProvider(&topics{}))
	for name, c := range map[string]struct {
		s    *service
		args embedservice.RankArgs
		code uint16
	}{
		"no query":   {s, embedservice.RankArgs{ServiceArgs: user(1), Query: " ", Items: things}, http.StatusBadRequest},
		"too many":   {s, embedservice.RankArgs{ServiceArgs: user(1), Query: "a", Items: make([]embedservice.RankItem, embedservice.MaxRankItems+1)}, http.StatusBadRequest},
		"no items":   {s, embedservice.RankArgs{ServiceArgs: user(1), Query: "a"}, http.StatusOK},
		"signed out": {s, embedservice.RankArgs{ServiceArgs: features.ServiceArgs{Principal: features.AnonymousPrincipal()}, Query: "a", Items: things}, http.StatusForbidden},
		"no model":   {newService(), embedservice.RankArgs{ServiceArgs: user(1), Query: "a", Items: things}, http.StatusServiceUnavailable},
	} {
		if got := c.s.Rank(c.args).Common.Code; got != c.code {
			t.Errorf("%s: code %d, want %d", name, got, c.code)
		}
	}
}

func TestVectorCacheForgetsTheOldest(t *testing.T) {
	var c vectorCache
	big := make([]float32, maxVectorBytes/4/2) // two fit
	c.put(vectorKey{1}, big)
	c.put(vectorKey{2}, big)
	c.get(vectorKey{1})
	c.put(vectorKey{3}, big)
	if _, ok := c.get(vectorKey{2}); ok {
		t.Error("the one used longest ago is still kept")
	}
	if _, ok := c.get(vectorKey{1}); !ok {
		t.Error("the one just used was forgotten")
	}
}

func ids(resp embedservice.RankResponse) []string {
	var out []string
	for _, m := range resp.Matches {
		out = append(out, m.ID)
	}
	return out
}
