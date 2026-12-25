package impl

import (
	"cmp"
	"container/list"
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
)

const (
	rankLimit = 10
	// maxRankText is how much of an item is embedded: a list's items are
	// names with a line about each.
	maxRankText = 500
	// nearBest is how close to the best match's similarity another must be:
	// every item has some similarity to every query, so without it a list
	// would never be narrowed.
	nearBest = 0.9
)

// Rank embeds the query and the items it has not embedded before, and gives
// the items closest to it. The query is embedded on every call, so the model
// policy is checked even when every item is remembered.
func (s *service) Rank(args embedservice.RankArgs) embedservice.RankResponse {
	resource := authz.Tenant(args.Principal)
	if err := authz.Check(args.Context(), args.Principal, "retrieval.read", resource).Err("retrieval.read", resource); err != nil {
		return embedservice.RankResponse{Common: *args.Fail(authz.Status, err)}
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return embedservice.RankResponse{Common: *args.Fail(http.StatusBadRequest, log.Code("no_query").New("no query to rank by"))}
	}
	if len(args.Items) > embedservice.MaxRankItems {
		return embedservice.RankResponse{Common: *args.Fail(http.StatusBadRequest, log.Code("too_many_items").Errorf("at most %d items can be ranked at once", embedservice.MaxRankItems))}
	}
	if len(args.Items) == 0 {
		return embedservice.RankResponse{Common: features.OK()}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = rankLimit
	}
	call := args.ServiceArgs
	call.Meta = call.Meta.WithFeature("list-search")
	// What a list says names no data class, so it counts as the default
	call.Meta.Classes |= dataclass.Of(dataclass.Default)

	asked := s.Embed(embedservice.EmbedArgs{ServiceArgs: call, Texts: []string{cut(query)}, Purpose: embedservice.PurposeQuery})
	if asked.Common.Code != http.StatusOK {
		return embedservice.RankResponse{Common: asked.Common}
	}

	// Tenants never share remembered vectors
	scope := fmt.Sprintf("%d\x00%s\x00", args.Principal.TenantID, asked.Model)
	vectors := make([][]float32, len(args.Items))
	keys := make([]vectorKey, len(args.Items))
	missing := map[vectorKey]int{} // its place among the texts to embed
	var texts []string
	for i, it := range args.Items {
		text := cut(it.Text)
		if text == "" {
			continue
		}
		keys[i] = sha256.Sum256([]byte(scope + text))
		if v, ok := s.vectors.get(keys[i]); ok {
			vectors[i] = v
		} else if _, ok := missing[keys[i]]; !ok {
			missing[keys[i]] = len(texts)
			texts = append(texts, text)
		}
	}
	if len(texts) > 0 {
		made := s.Embed(embedservice.EmbedArgs{ServiceArgs: call, Texts: texts})
		if made.Common.Code != http.StatusOK {
			return embedservice.RankResponse{Common: made.Common}
		}
		for i, k := range keys {
			if at, ok := missing[k]; ok {
				vectors[i] = made.Vectors[at]
			}
		}
		for k, at := range missing {
			s.vectors.put(k, made.Vectors[at])
		}
	}

	matches := make([]embedservice.RankMatch, 0, len(args.Items))
	for i, v := range vectors {
		if v != nil {
			matches = append(matches, embedservice.RankMatch{ID: args.Items[i].ID, Score: dot(asked.Vectors[0], v)})
		}
	}
	slices.SortStableFunc(matches, func(a, b embedservice.RankMatch) int { return cmp.Compare(b.Score, a.Score) })
	matches = matches[:min(limit, len(matches))]
	for i, m := range matches {
		if m.Score <= 0 || m.Score < matches[0].Score*nearBest {
			matches = matches[:i]
			break
		}
	}
	return embedservice.RankResponse{Common: features.OK(), Matches: matches}
}

// cut is a text trimmed to what Rank embeds.
func cut(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > maxRankText {
		text = strings.TrimSpace(strings.ToValidUTF8(text[:maxRankText], ""))
	}
	return text
}

// dot is two unit vectors' cosine similarity.
func dot(a, b []float32) float64 {
	sum := 0.0
	for i := range min(len(a), len(b)) {
		sum += float64(a[i]) * float64(b[i])
	}
	return sum
}

type vectorKey [sha256.Size]byte

// maxVectorBytes bounds what one process remembers: about 10,000 items at
// 768 dimensions.
const maxVectorBytes = 32 << 20

// vectorCache remembers the vectors used last, by a hash of the tenant, the
// model and the text. It is only a saving: a process that has not seen a
// list embeds it again.
type vectorCache struct {
	mu    sync.Mutex
	byKey map[vectorKey]*list.Element
	used  list.List // the latest first
	bytes int
}

type cachedVector struct {
	key    vectorKey
	vector []float32
}

func (c *vectorCache) get(k vectorKey) ([]float32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.byKey[k]
	if !ok {
		return nil, false
	}
	c.used.MoveToFront(e)
	return e.Value.(cachedVector).vector, true
}

func (c *vectorCache) put(k vectorKey, v []float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byKey[k]; ok {
		return
	}
	if c.byKey == nil {
		c.byKey = map[vectorKey]*list.Element{}
	}
	c.byKey[k] = c.used.PushFront(cachedVector{k, v})
	c.bytes += 4 * len(v)
	for c.bytes > maxVectorBytes {
		last := c.used.Remove(c.used.Back()).(cachedVector)
		delete(c.byKey, last.key)
		c.bytes -= 4 * len(last.vector)
	}
}
