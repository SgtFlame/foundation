package impl

import (
	"context"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
	"github.com/SgtFlame/foundation/backend/features/index/services/indexservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

// Reindex walks the root and queues every volume markdown file whose sidecar
// is missing or out of date (every one with args.Force). It also forgets the
// files that no longer exist, in the stores and their sidecars.
func (s *service) Reindex(args indexservice.ReindexArgs) indexservice.ReindexResponse {
	if s.embedder == nil || s.stores == nil {
		return indexservice.ReindexResponse{Common: *args.Fail(http.StatusServiceUnavailable, errNotConfigured())}
	}
	desc := s.embedder.Describe(embedservice.DescribeArgs{ServiceArgs: args.ServiceArgs})
	if f := failed(desc.Common); f != nil {
		return indexservice.ReindexResponse{Common: *f}
	}
	ctx := args.Context()

	// Every tenant's root is indexed into its own store (forge 68s-1)
	tenants, err := kbservice.Tenants(s.root)
	if err != nil {
		return indexservice.ReindexResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
	}
	queued := 0
	for _, tenant := range tenants {
		root := kbservice.TenantRoot(s.root, tenant)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // skip what cannot be read
			}
			if d.IsDir() {
				return nil
			}
			if source := indexservice.SourceFile(p); source != "" {
				if _, err := os.Stat(source); err != nil {
					_ = os.Remove(p) // an orphaned sidecar
				}
				return nil
			}
			if !indexable(p) || !volumeservice.InsideVolume(root, filepath.Dir(p)) {
				return nil
			}
			if args.Force || stale(p, desc) {
				s.queue.push(p, args.Force)
				queued++
			}
			return nil
		})
		if err != nil {
			return indexservice.ReindexResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
		}
		if err := s.forgetMissing(ctx, tenant); err != nil {
			log.Tags("reindex").Log(ctx, slog.LevelWarn, err, "cannot forget removed files")
		}
	}
	return indexservice.ReindexResponse{Common: features.OK(), Queued: queued}
}

// stale reports whether file's sidecar does not describe its current content
// embedded by the current model. A keyword-only file is always stale: the
// policy or its Volume's class may since allow the model.
func stale(file string, desc embedservice.DescribeResponse) bool {
	meta, err := indexservice.ReadMeta(file)
	if err != nil || meta.Version != indexservice.MetaVersion || meta.Model != desc.Model || meta.Dimensions != desc.Dimensions || meta.KeywordOnly {
		return true
	}
	content, err := os.ReadFile(file)
	return err != nil || hashText(string(content)) != meta.FileHash
}

// forgetMissing removes the stored chunks of files that no longer exist.
func (s *service) forgetMissing(ctx context.Context, tenant uint64) error {
	store, err := s.storeOf(ctx, tenant)
	if err != nil {
		return err
	}
	paths, err := store.Paths(ctx)
	if err != nil {
		return err
	}
	for _, rel := range paths {
		if _, err := os.Stat(s.abs(tenant, rel)); err == nil {
			continue
		}
		s.indexMu.Lock()
		err := s.removeFile(ctx, s.abs(tenant, rel))
		s.indexMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
