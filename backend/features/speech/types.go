package speech

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

// Prepared is a synthesize a type is about to speak: its SSML in the
// type's dialect and the hash naming its clip.
type Prepared struct {
	Args       SynthesizeArgs
	Voice      Voice
	SSML       string
	Hash       string
	Characters int
}

// Prepare checks a synthesize's arguments and renders its segment for a
// type: the voice found among the type's voices (notFound otherwise), the
// format defaulted to the type's own (notSupported for one it lacks).
func Prepare(raw json.RawMessage, typeID, dialect string, voices []Voice, formats []string) (Prepared, error) {
	var a SynthesizeArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return Prepared{}, connectors.Errorf(connectors.CodeInvalid, "the arguments are not synthesize's: %v", err)
	}
	if err := a.Check(); err != nil {
		return Prepared{}, err
	}
	if a.Format == "" {
		a.Format = formats[0]
	}
	if !contains(formats, a.Format) {
		return Prepared{}, connectors.Errorf(connectors.CodeNotSupported, "%s cannot make %s audio", typeID, a.Format)
	}
	var v *Voice
	for i := range voices {
		if voices[i].ID == a.Voice {
			v = &voices[i]
		}
	}
	if v == nil {
		return Prepared{}, connectors.Errorf(connectors.CodeNotFound, "%s has no voice %q", typeID, a.Voice)
	}
	x, err := ssml.Render(a.Segment, v.Ssml(), dialect, a.Lexicon)
	if err != nil {
		return Prepared{}, connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	return Prepared{Args: a, Voice: *v, SSML: x, Hash: ssml.Hash(x, v.ID, typeID, a.Format), Characters: ssml.Characters(a.Segment)}, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ContentType is a format's media type.
func ContentType(format string) string {
	switch format {
	case FormatOpus:
		return "audio/ogg"
	case FormatWAV:
		return "audio/wav"
	}
	return "audio/mpeg"
}

func extension(format string) string {
	switch format {
	case FormatOpus:
		return ".ogg"
	case FormatWAV:
		return ".wav"
	}
	return ".mp3"
}

// Store keeps a spoken clip as a file the caller uploaded and gives
// synthesize's result.
func Store(ctx adapter.Context, files recordsfiles.Files, p Prepared, typeID string, audio []byte, durationMs int) (json.RawMessage, error) {
	if files == nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "there is no file store to keep audio in")
	}
	if len(audio) > MaxAudioBytes {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the audio is over %d MB: split the segment", MaxAudioBytes>>20)
	}
	name := p.Args.Name
	if name == "" {
		name = p.Args.Key
	}
	name = safeName(name) + extension(p.Args.Format)
	ref, err := files.Put(ctx, ctx.Tenant(), ctx.Args.Principal.UserID, name, ContentType(p.Args.Format), bytes.NewReader(audio), MaxAudioBytes)
	if err != nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "the audio cannot be stored: %v", err)
	}
	return json.Marshal(Synthesized{File: ref, DurationMs: durationMs, Characters: p.Characters, Voice: p.Voice.ID, Provider: typeID, Hash: p.Hash, SpokenAt: time.Now().UTC().Format(time.RFC3339Nano), Request: p.Args.Request})
}

func safeName(s string) string {
	out := []rune{}
	for _, r := range s {
		if r == '/' || r == '\\' || r < 0x20 {
			r = '-'
		}
		out = append(out, r)
		if len(out) >= 80 {
			break
		}
	}
	if len(out) == 0 {
		return "narration"
	}
	return string(out)
}
