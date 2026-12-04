package volumeservice

import (
	"path/filepath"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
)

// Resource is the access path of dir: the Volume holding it
// ("tenant:1/volume:<id>"), or the knowledge base's folders outside any
// Volume ("tenant:1/kb"). Grants on a Volume cover its files and folders.
func Resource(p features.Principal, root, dir string) string {
	for ; ; dir = filepath.Dir(dir) {
		if marker, err := ReadMarker(dir); err == nil {
			return authz.Tenant(p) + "/" + authz.Resource("volume", marker.ID)
		}
		if dir == root || dir == filepath.Dir(dir) {
			return authz.Tenant(p) + "/kb"
		}
	}
}

// Check checks read or write ("read"/"write") on dir: volume.<access> inside
// a Volume, kb.<access> outside one. It fails with authz.Status.
func Check(args features.ServiceArgs, root, dir, access string) *features.ServiceResponse {
	if access == "write" && Mirrored(root, dir) {
		return args.Fail(authz.Status, Log.Code("volume_read_only").Errorf("this Volume mirrors a git repository: change the repository instead"))
	}
	res := Resource(args.Principal, root, dir)
	action := "kb." + access
	if filepath.Base(res) != "kb" {
		action = "volume." + access
	}
	if err := authz.Check(args.Context(), args.Principal, action, res).Err(action, res); err != nil {
		return args.Fail(authz.Status, err)
	}
	return nil
}

// May tells whether the principal has access ("read"/"write") to dir,
// without failing.
func May(args features.ServiceArgs, root, dir, access string) bool {
	if access == "write" && Mirrored(root, dir) {
		return false
	}
	res := Resource(args.Principal, root, dir)
	action := "kb." + access
	if filepath.Base(res) != "kb" {
		action = "volume." + access
	}
	return authz.Check(args.Context(), args.Principal, action, res).Allowed
}

// ClassOf is the data class of dir's Volume (forge 64f-2); a folder
// outside every Volume is dataclass.Default.
func ClassOf(root, dir string) dataclass.Class {
	for ; ; dir = filepath.Dir(dir) {
		if marker, err := ReadMarker(dir); err == nil {
			return marker.Class.Or(dataclass.Default)
		}
		if dir == root || dir == filepath.Dir(dir) {
			return dataclass.Default
		}
	}
}

// Mirrored tells whether dir lies in a Volume that mirrors a git
// repository (forge 24e), which no person may write.
func Mirrored(root, dir string) bool {
	for ; ; dir = filepath.Dir(dir) {
		if marker, err := ReadMarker(dir); err == nil {
			return marker.Mirror != nil
		}
		if dir == root || dir == filepath.Dir(dir) {
			return false
		}
	}
}
