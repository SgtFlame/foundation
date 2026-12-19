// Package contracttest is the suite every speech.synthesize@1 type passes
// (forge 170k-4): the Speech test server, and Azure against its stand-in.
package contracttest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/speech"
)

// Caller calls one speech.synthesize operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the type under test offers.
type Options struct {
	// Voice is one of its voices, speaking Language (e.g. en-US).
	Voice, Language string
	// Files is the store its clips are kept in, read back by the suite.
	Files recordsfiles.Files
	// Tenant is the tenant the calls run in.
	Tenant uint64
}

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: check answers; voices lists Voice with its
// language, and a language filter keeps to it; synthesize keeps a clip
// (a file the store holds, of a known audio type) with a duration, the
// characters said, the voice, the provider and a hash, the same hash for
// the same segment; an empty segment, a missing key and an unknown format
// are invalid, an unknown voice notFound.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	if _, err := call("check", map[string]any{}); err != nil {
		t.Fatalf("check: %v", err)
	}
	raw, err := call("voices", map[string]any{})
	if err != nil {
		t.Fatalf("voices: %v", err)
	}
	var vs speech.Voices
	if err := json.Unmarshal(raw, &vs); err != nil || vs.Provider == "" {
		t.Fatalf("voices: %s %v", raw, err)
	}
	found := false
	for _, v := range vs.Voices {
		if v.ID == "" || v.Name == "" || v.Language == "" {
			t.Fatalf("an incomplete voice: %+v", v)
		}
		found = found || (v.ID == o.Voice && v.Language == o.Language)
	}
	if !found {
		t.Fatalf("voices has no %s in %s: %s", o.Voice, o.Language, raw)
	}
	raw, err = call("voices", map[string]any{"language": o.Language[:2]})
	if err != nil {
		t.Fatalf("voices %s: %v", o.Language, err)
	}
	_ = json.Unmarshal(raw, &vs)
	for _, v := range vs.Voices {
		if !speech.InLanguage(v, o.Language[:2]) {
			t.Fatalf("voices %s gave %+v", o.Language[:2], v)
		}
	}

	seg := map[string]any{"id": "s1", "spans": []map[string]any{{"text": "Open the "}, {"text": "Lessons", "emphasis": "strong"}, {"breakMs": 300}, {"text": "tab & press New."}}}
	speak := func(key string) speech.Synthesized {
		t.Helper()
		raw, err := call("synthesize", map[string]any{"segment": seg, "voice": o.Voice, "key": key, "name": "Step one"})
		if err != nil {
			t.Fatalf("synthesize: %v", err)
		}
		var s speech.Synthesized
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatalf("synthesize: %s %v", raw, err)
		}
		if s.File.ID == "" || s.DurationMs <= 0 || s.Characters != 32 || s.Voice != o.Voice || s.Provider == "" || s.Hash == "" {
			t.Fatalf("an incomplete clip: %s", raw)
		}
		switch s.File.ContentType {
		case "audio/mpeg", "audio/ogg", "audio/wav":
		default:
			t.Fatalf("content type %q", s.File.ContentType)
		}
		if o.Files != nil {
			r, ref, ok, err := o.Files.Open(context.Background(), o.Tenant, s.File.ID)
			if err != nil || !ok {
				t.Fatalf("the clip %s is not stored: %v", s.File.ID, err)
			}
			b, _ := io.ReadAll(r)
			_ = r.Close()
			if len(b) == 0 || ref.ContentType != s.File.ContentType {
				t.Fatalf("the stored clip: %d bytes, %+v", len(b), ref)
			}
		}
		return s
	}
	a, b := speak("contract-1"), speak("contract-2")
	if a.Hash != b.Hash {
		t.Fatalf("one segment, two hashes: %s %s", a.Hash, b.Hash)
	}

	refused := func(args map[string]any, code string) {
		t.Helper()
		if _, err := call("synthesize", args); Code(err) != code {
			t.Fatalf("synthesize %v: want %s, got %v", args, code, err)
		}
	}
	refused(map[string]any{"segment": map[string]any{"id": "s1", "spans": []any{}}, "voice": o.Voice, "key": "k"}, connectors.CodeInvalid)
	refused(map[string]any{"segment": seg, "voice": o.Voice}, connectors.CodeInvalid)
	refused(map[string]any{"segment": seg, "voice": o.Voice, "key": "k", "format": "flac"}, connectors.CodeInvalid)
	refused(map[string]any{"segment": seg, "voice": "no-such-voice", "key": "k"}, connectors.CodeNotFound)
}
