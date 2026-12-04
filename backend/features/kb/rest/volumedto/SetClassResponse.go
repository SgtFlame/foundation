package volumedto

import (
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

type SetClassResponse struct {
	rest.Status
}

// SetClassResponseFrom converts the service's SetClassResponse; its code is
// carried by the HTTP status rather than the body.
func SetClassResponseFrom(resp volumeservice.SetClassResponse) SetClassResponse {
	return SetClassResponse{Status: rest.StatusFrom(resp.Common)}
}
