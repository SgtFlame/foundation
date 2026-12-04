package volumedto

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
	"github.com/SgtFlame/foundation/backend/features/kb/rest/kbdto"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

type SetClassRequest struct {
	Path  kbdto.VolumePath `json:"path"`
	Class string           `json:"class"`
}

// ToArgs converts the request to the service's SetClassArgs.
func (r SetClassRequest) ToArgs(args features.ServiceArgs) volumeservice.SetClassArgs {
	return volumeservice.SetClassArgs{
		ServiceArgs: args,
		Path:        r.Path.ToVolumePath(),
		Class:       dataclass.Class(r.Class),
	}
}
