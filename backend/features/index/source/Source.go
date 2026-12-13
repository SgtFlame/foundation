// Package indexsource contributes the index's chunks to retrieval as the
// library source (documentation/ContextRetrieval.md): Volume text,
// on the Library side of the Chronicle ↔ Library dial.
package indexsource

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/index/services/indexservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
)

// ID names the source in settings, round segments and feedback.
const ID = "library"

// Stores gives a tenant's store of chunks (forge 68s-1: each tenant's own).
type Stores func(ctx context.Context, tenant uint64) (indexservice.Store, error)

// Single keeps every tenant's chunks in one store (tests).
func Single(store indexservice.Store) Stores {
	return func(context.Context, uint64) (indexservice.Store, error) { return store, nil }
}

// Contribute registers the library source, searching the caller's
// tenant's store; base is the knowledge base directory holding each
// tenant's root, whose sidecars give each chunk's position.
func Contribute(reg *extensions.Registry, stores Stores, base string) {
	retrieval.Sources.Register(reg, retrieval.Source{
		Descriptor: extensions.Descriptor{ID: ID, Order: 200, Source: "index"},
		Title:      "Volumes",
		Axis:       retrieval.AxisLibrary,
		VectorSearch: func(ctx context.Context, vector []float32, k int, f retrieval.Filter) ([]retrieval.Segment, error) {
			src, store, err := tenantOf(ctx, stores, base)
			if err != nil {
				return nil, err
			}
			matches, err := store.VectorSearch(ctx, vector, k, indexservice.Filter{VolumeIDs: f.VolumeIDs, ExceptVolumeIDs: f.ExceptVolumeIDs})
			return src.segments(readable(ctx, matches)), err
		},
		KeywordSearch: func(ctx context.Context, query string, k int, f retrieval.Filter) ([]retrieval.Segment, error) {
			src, store, err := tenantOf(ctx, stores, base)
			if err != nil {
				return nil, err
			}
			matches, err := store.KeywordSearch(ctx, query, k, indexservice.Filter{VolumeIDs: f.VolumeIDs, ExceptVolumeIDs: f.ExceptVolumeIDs})
			return src.segments(readable(ctx, matches)), err
		},
	})
}

// tenantOf is the call's tenant's root and store; a call naming no
// principal is the default tenant's.
func tenantOf(ctx context.Context, stores Stores, base string) (source, indexservice.Store, error) {
	p, _, _ := features.CallFrom(ctx)
	tenant := p.TenantID
	if tenant == 0 {
		tenant = features.LocalTenantID
	}
	store, err := stores(ctx, tenant)
	return source{root: kbservice.TenantRoot(base, tenant)}, store, err
}

// readable keeps the matches in Volumes the call's principal may read.
func readable(ctx context.Context, matches []indexservice.Match) []indexservice.Match {
	p, _, ok := features.CallFrom(ctx)
	if !ok {
		return matches
	}
	may := map[uint64]bool{}
	out := matches[:0]
	for _, m := range matches {
		allowed, seen := may[m.VolumeID]
		if !seen {
			res := authz.Tenant(p) + "/" + authz.Resource("volume", m.VolumeID)
			allowed = authz.Check(ctx, p, "volume.read", res).Allowed
			may[m.VolumeID] = allowed
		}
		if allowed {
			out = append(out, m)
		}
	}
	return out
}

type source struct {
	root string
}

// segments turns matches into segments, locating each chunk from its
// file's sidecar; positions are best effort.
func (s source) segments(matches []indexservice.Match) []retrieval.Segment {
	metas := map[string]indexservice.Meta{}
	classes := map[uint64]dataclass.Class{}
	out := make([]retrieval.Segment, 0, len(matches))
	for _, m := range matches {
		meta, ok := metas[m.Path]
		if !ok {
			meta, _ = indexservice.ReadMeta(filepath.Join(s.root, filepath.FromSlash(m.Path)))
			metas[m.Path] = meta
		}
		loc := retrieval.Location{VolumeID: m.VolumeID, Path: m.Path}
		if m.Ordinal < len(meta.Chunks) && meta.Chunks[m.Ordinal].Hash == m.Hash {
			c := meta.Chunks[m.Ordinal]
			loc.Start, loc.End, loc.StartLine, loc.EndLine, loc.Heading = c.Start, c.End, c.StartLine, c.EndLine, c.Heading
		}
		out = append(out, retrieval.Segment{
			SourceID: ID,
			ID:       m.Path + "#" + strconv.Itoa(m.Ordinal),
			Key:      m.Hash,
			Title:    title(m.Path, loc.Heading),
			Text:     m.Text,
			Location: loc,
			Class:    s.classOf(m.VolumeID, m.Path, classes),
		})
	}
	return out
}

// title is the file's folders and name without its extension, then its
// heading: "veritas/notes › Install".
func title(path, heading string) string {
	dir, base := "", path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		dir, base = path[:i+1], path[i+1:]
	}
	if name, _, ok := kbservice.SplitFile(base); ok {
		base = name
	}
	if heading == "" {
		return dir + base
	}
	return dir + base + " › " + strings.ReplaceAll(heading, " > ", " › ")
}

// classOf is the data class of the Volume holding path (forge 64f-2),
// read once per Volume.
func (s source) classOf(volumeID uint64, path string, classes map[uint64]dataclass.Class) dataclass.Class {
	if c, ok := classes[volumeID]; ok {
		return c
	}
	c := volumeservice.ClassOf(s.root, filepath.Dir(filepath.Join(s.root, filepath.FromSlash(path))))
	classes[volumeID] = c
	return c
}
