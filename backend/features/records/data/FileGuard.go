package data

import (
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/records"
)

// FileGuard is a feature's say over the files of records beside the
// records' own rules (forge 68v-1: a Nexus message's files, which a space's
// roles decide). An error's public text is shown to the person.
type FileGuard interface {
	// SetFiles decides whether the principal may set added on a record of
	// entity, which holds refs in all once it is set.
	SetFiles(args features.ServiceArgs, d Deps, entity string, r Record, refs, added []records.FileRef) error
	// OpenFile decides whether the principal, who reads the record, may
	// open its files.
	OpenFile(args features.ServiceArgs, d Deps, entity string, r Record) error
}

var (
	guardMu    sync.RWMutex
	fileGuards = map[string]FileGuard{}
)

// GuardFiles registers g under id, replacing what id held before (a server
// set up again in one process, as tests do); nil removes it.
func GuardFiles(id string, g FileGuard) {
	guardMu.Lock()
	defer guardMu.Unlock()
	if g == nil {
		delete(fileGuards, id)
		return
	}
	fileGuards[id] = g
}

func guards() []FileGuard {
	guardMu.RLock()
	defer guardMu.RUnlock()
	out := make([]FileGuard, 0, len(fileGuards))
	for _, g := range fileGuards {
		out = append(out, g)
	}
	return out
}

// MayOpenFile asks the file guards whether the principal, who reads r, may
// open its files.
func MayOpenFile(args features.ServiceArgs, d Deps, entity string, r Record) error {
	for _, g := range guards() {
		if err := g.OpenFile(args, d, entity, r); err != nil {
			return err
		}
	}
	return nil
}
