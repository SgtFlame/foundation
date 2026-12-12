package collabdto

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
)

// OpenDocRequest opens the room of a document of a kind: for "record",
// ref is {entity, id, field}.
type OpenDocRequest struct {
	Kind string          `json:"kind"`
	Ref  json.RawMessage `json:"ref"`
	// Tenant names the global tenant for a document of one of its spaces
	// (forge 68f-2), opened by a member as a Global spaces administrator
	// or its guest (liveservice.MemberArgs), as a live frame names it; any
	// other tenant is ignored, and the principal's own is used
	Tenant string `json:"tenant,omitempty"`
}

// ToArgs converts the request to the service's OpenDocArgs.
func (r OpenDocRequest) ToArgs(args features.ServiceArgs) collabservice.OpenDocArgs {
	return collabservice.OpenDocArgs{ServiceArgs: args, Kind: r.Kind, Ref: r.Ref}
}
