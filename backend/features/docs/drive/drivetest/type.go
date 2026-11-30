package drivetest

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/docs/drive"
)

// TypeID is the test type: docs.drive@1 on a drivetest server, its
// access token a plain setting, for app tests without a Google sign-in.
const TypeID = "docs.drivetest"

// Type is the test type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{drive.ContractRef}, Source: connectors.SourceBuiltin,
		Settings: json.RawMessage(`{"type":"object","properties":{"accessToken":{"type":"string","title":"Access token","description":"The token the test drive accepts"}}}`),
		Meta:     connectors.Meta{Title: "Drive test server", Description: "An in-memory drive answering docs.drive@1 for tests, its access token a plain setting rather than a Google sign-in.", Tags: []string{"docs", "drive", "test"}},
	}
}

// Impl is the test type's implementation on the drive at url (an
// httptest server of this package's Server), exports kept in files.
func Impl(url string, files func() drive.Store) adapter.Impl {
	impl := drive.Impl(drive.Options{Base: url, Files: files})
	impl.Type = TypeID
	return impl
}
