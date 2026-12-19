package volumedto

import (
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

type DeployResponse struct {
	rest.Status
	VolumeID  uint64   `json:"volumeId,string"`
	Version   string   `json:"version"`
	Written   []string `json:"written"`
	Removed   []string `json:"removed"`
	Unchanged []string `json:"unchanged"`
}

// DeployResponseFrom converts the service's DeployResponse; its code is
// carried by the HTTP status rather than the body.
func DeployResponseFrom(resp volumeservice.DeployResponse) DeployResponse {
	return DeployResponse{Status: rest.StatusFrom(resp.Common), VolumeID: resp.VolumeID, Version: resp.Version,
		Written: orEmpty(resp.Written), Removed: orEmpty(resp.Removed), Unchanged: orEmpty(resp.Unchanged)}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
