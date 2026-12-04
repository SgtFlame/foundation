package embedservice

import "context"

// Provider is one AI vendor's embedding API.
type Provider interface {
	EmbedModel() ModelInfo
	// Embed embeds at most ModelInfo.MaxBatch texts. Errors should be
	// *providers.Error so they carry a status.
	Embed(ctx context.Context, in EmbedInput) (EmbedOutput, error)
}

type ModelInfo struct {
	// Provider is the catalog's provider of Model (forge 64f-3); empty is
	// gemini
	Provider   string
	Model      string
	Dimensions int
	MaxBatch   int
}

type EmbedInput struct {
	// Provider is the catalog's provider of Model, for a provider routing
	// calls (forge 64f-3); empty is the default's
	Provider string
	// Dimensions is the size asked of a model that makes any size; 0 is
	// the provider's own setting
	Dimensions int
	Model      string
	Texts      []string
	Purpose    Purpose
	Title      string
}

type EmbedOutput struct {
	Vectors [][]float32
	Usage   Usage
}
