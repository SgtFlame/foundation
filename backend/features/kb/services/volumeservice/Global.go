package volumeservice

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
)

// Global managed Volumes (forge 170j-6): a managed Volume deployed into
// the global tenant with Global set, such as the Axiom Documentation, is
// read by every member of every tenant (users, their agents, apps and
// background work, never anonymous visitors, submitters or guests; a
// guest reads it through a space that attaches it, 68s-2). Other tenants
// name its files by the same path as the global tenant does,
// managed/<name>/…: Locate finds them there.

// GlobalVolume is one global managed Volume.
type GlobalVolume struct {
	ID    uint64
	Name  string
	Title string
	Dir   string
	Class string
}

// MayReadGlobal tells whether p reads the global managed Volumes by
// being a member somewhere.
func MayReadGlobal(p features.Principal) bool {
	if p.Guest {
		return false
	}
	switch p.Kind {
	case features.PrincipalUser, features.PrincipalAgent, features.PrincipalApp, features.PrincipalService:
		return true
	}
	return false
}

// GlobalVolumes lists the global managed Volumes under base.
func GlobalVolumes(base string) []GlobalVolume {
	root := kbservice.TenantRoot(base, features.GlobalTenantID)
	entries, err := os.ReadDir(filepath.Join(root, ManagedFolder))
	if err != nil {
		return nil
	}
	var out []GlobalVolume
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, ManagedFolder, e.Name())
		if m, err := ReadMarker(dir); err == nil && m.Managed != nil && m.Managed.Global {
			out = append(out, GlobalVolume{ID: m.ID, Name: m.Managed.Name, Title: m.Managed.Title, Dir: dir, Class: string(m.Class)})
		}
	}
	return out
}

// GlobalIDs is the ids of the global managed Volumes under base.
func GlobalIDs(base string) []uint64 {
	var ids []uint64
	for _, v := range GlobalVolumes(base) {
		ids = append(ids, v.ID)
	}
	return ids
}

// Locate is the root under base in which p finds rel (a path from a
// tenant's root, with / separators): p's own, unless rel lies in a
// managed Volume p's own root does not hold and the global tenant holds
// as a global one p may read.
func Locate(base string, p features.Principal, rel string) string {
	own := kbservice.RootFor(base, p)
	segs := strings.Split(strings.Trim(filepath.ToSlash(rel), "/"), "/")
	if len(segs) < 2 || segs[0] != ManagedFolder || !MayReadGlobal(p) {
		return own
	}
	if _, err := os.Stat(ManagedDir(own, segs[1])); err == nil {
		return own
	}
	global := kbservice.TenantRoot(base, features.GlobalTenantID)
	if m, ok := ManagedOf(global, segs[1]); ok && m.Managed.Global {
		return global
	}
	return own
}

// readsGlobal tells whether dir lies in a global managed Volume p reads
// by being a member.
func readsGlobal(p features.Principal, root, dir string) bool {
	if !MayReadGlobal(p) {
		return false
	}
	marker, ok := VolumeOf(root, dir)
	return ok && marker.Managed != nil && marker.Managed.Global
}

// GlobalFile tells whether file (an absolute path under base) lies in a
// global managed Volume p reads by being a member, so a room of it
// admits p from any tenant, read only.
func GlobalFile(base string, p features.Principal, file string) bool {
	global := kbservice.TenantRoot(base, features.GlobalTenantID)
	return kbservice.Within(global, file) && readsGlobal(p, global, filepath.Dir(file))
}
