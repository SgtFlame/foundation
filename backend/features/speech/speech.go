// Package speech is text to speech (forge 170k-4, documentation
// Speech.md): the provider-neutral contract speech.synthesize@1 (a
// narration segment spoken by a voice into an audio file in the tenant's
// file store; the voices a type offers), Azure AI Speech's type
// (speech/azure), the Speech test server (speech/speechtest), the suite
// every type passes (speech/contracttest) and the Synthesize speech node.
// Narration is Axiom's own markup (features/text/ssml), rendered to SSML by
// each type with ssml.Render, never typed as SSML. Every call goes through
// the connector bus, keyed, so a retry pays once, and each one a provider
// answers is a usage record of feature speech with its cost by characters.
package speech

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

// The contract's reference.
const (
	ContractID  = "speech.synthesize"
	ContractRef = "speech.synthesize@1"
	source      = "speech"
)

// Audio formats.
const (
	FormatMP3  = "mp3"
	FormatOpus = "opus"
	FormatWAV  = "wav"
)

// Formats are the audio formats a synthesize may ask for; a type answers
// notSupported for one it cannot make, and "" is the type's own choice.
var Formats = []string{FormatMP3, FormatOpus, FormatWAV}

// MaxAudioBytes is the largest clip kept.
const MaxAudioBytes = 20 << 20

// Voice is a voice a type offers.
type Voice struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Language string   `json:"language"`
	Gender   string   `json:"gender,omitempty"`
	Styles   []string `json:"styles,omitempty"`
}

// Ssml is what ssml.Render needs of it.
func (v Voice) Ssml() ssml.Voice { return ssml.Voice{ID: v.ID, Language: v.Language, Styles: v.Styles} }

// VoicesArgs are voices' arguments.
type VoicesArgs struct {
	Language string `json:"language,omitempty"`
}

// Voices are voices' result.
type Voices struct {
	Voices   []Voice `json:"voices"`
	Provider string  `json:"provider"`
}

// SynthesizeArgs are synthesize's arguments: one segment, so each clip
// starts where the editor knows.
type SynthesizeArgs struct {
	Segment ssml.Segment `json:"segment"`
	Voice   string       `json:"voice"`
	Format  string       `json:"format,omitempty"`
	Lexicon []ssml.Word  `json:"lexicon,omitempty"`
	// Key makes the call idempotent: a retry with the same key is not
	// synthesized (nor paid for) again. Hash names it by what it says.
	Key  string `json:"key"`
	Name string `json:"name,omitempty"`
	// Request is the caller's id for this call, given back in the
	// result: a result naming another request is the ledger's answer to
	// an earlier call with the key, already paid for.
	Request string `json:"request,omitempty"`
}

// Synthesized is synthesize's result.
type Synthesized struct {
	File       records.FileRef `json:"file"`
	DurationMs int             `json:"durationMs"`
	Characters int             `json:"characters"`
	Voice      string          `json:"voice"`
	Provider   string          `json:"provider"`
	Hash       string          `json:"hash"`
	// SpokenAt is when the provider spoke it; Request the request that
	// asked (a retry the ledger answers gives the first call's, so usage
	// counts it once).
	SpokenAt string `json:"spokenAt,omitempty"`
	Request  string `json:"request,omitempty"`
}

// Check checks synthesize's arguments as every type must: a segment
// that passes ssml.Check, a voice, a known format, a key.
func (a SynthesizeArgs) Check() error {
	if ps := ssml.Check(ssml.Narration{Segments: []ssml.Segment{a.Segment}}); len(ps) > 0 {
		return connectors.Errorf(connectors.CodeInvalid, "%s: %s", strings.Replace(ps[0].Path, "segments.0", "segment", 1), ps[0].Message)
	}
	if strings.TrimSpace(a.Voice) == "" {
		return connectors.Errorf(connectors.CodeInvalid, "a synthesize names its voice")
	}
	if a.Format != "" && !slices.Contains(Formats, a.Format) {
		return connectors.Errorf(connectors.CodeInvalid, "format %q is not one of %s", a.Format, strings.Join(Formats, ", "))
	}
	if strings.TrimSpace(a.Key) == "" {
		return connectors.Errorf(connectors.CodeInvalid, "a synthesize has a key, so a retry pays once")
	}
	return nil
}

// Profile is what a type tells beyond its metadata: what a character
// costs, for usage records.
type Profile struct {
	// MicrosPerChar is what one character costs, in millionths of Currency.
	MicrosPerChar int64
	Currency      string
}

var profiles = map[string]Profile{}

// RegisterProfile records a type's profile (each type's package, at init).
func RegisterProfile(typeID string, p Profile) { profiles[typeID] = p }

// ProfileOf is a type's profile; the zero profile when it registered none.
func ProfileOf(typeID string) Profile { return profiles[typeID] }

// FileSchema is a stored file's JSON Schema.
const FileSchema = `{"type":"object","description":"A file in the tenant's file store, as a file field holds it","properties":{
  "id":{"type":"string","description":"The file's id"},
  "name":{"type":"string","description":"Its name"},
  "size":{"type":"integer","description":"Its size in bytes"},
  "contentType":{"type":"string","description":"Its media type, e.g. audio/mpeg"}},"required":["id"]}`

// SpanSchema and SegmentSchema are narration's, as features/text/ssml reads it.
const SegmentSchema = `{"type":"object","description":"One clip's worth of narration: spans of text with marks, or pauses","properties":{
  "id":{"type":"string","description":"The segment's id in its narration, e.g. s1"},
  "style":{"type":"string","description":"A speaking style, e.g. cheerful or calm, kept only where the voice lists it"},
  "spans":{"type":"array","description":"What it says, in order","items":{"type":"object","properties":{
    "text":{"type":"string","description":"Text to say"},
    "breakMs":{"type":"integer","description":"A pause of this many milliseconds (1 to 5000), in place of text"},
    "emphasis":{"type":"string","enum":["reduced","moderate","strong"],"description":"How strongly it is stressed"},
    "rate":{"type":"integer","description":"Percent faster (or slower when negative) than the voice's own, -50 to 100"},
    "pitch":{"type":"integer","description":"Percent higher or lower, -50 to 100"},
    "volume":{"type":"integer","description":"Percent louder or softer, -50 to 100"},
    "sayAs":{"type":"string","enum":["digits","characters","date","time","telephone","cardinal","ordinal"],"description":"How the text is read"},
    "alias":{"type":"string","description":"What is said in the text's place"},
    "phoneme":{"type":"string","description":"The text's pronunciation in IPA"}}}}},"required":["id","spans"]}`

const voiceSchema = `{"type":"object","properties":{
  "id":{"type":"string","description":"The voice's id, which synthesize names"},
  "name":{"type":"string","description":"Its name, for a person"},
  "language":{"type":"string","description":"Its language, e.g. en-US"},
  "gender":{"type":"string","description":"female, male or neutral, when the provider says"},
  "styles":{"type":"array","items":{"type":"string"},"description":"The speaking styles it can take, e.g. cheerful"}},"required":["id","name","language"]}`

// Contract is speech.synthesize@1.
func Contract() connectors.Contract {
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "Text to speech", Description: "Speaks narration with a synthetic voice into an audio file kept in the tenant's file store, for guided lessons and other spoken help: one segment at a time (text with emphasis, pauses, rate, pitch, volume, say-as and pronunciation marks, and a speaking style), with the voices a provider offers. The narration leaves the tenant for the provider.", Tags: []string{"speech", "tts", "voice", "audio", "narration"}},
		Operations: []connectors.Operation{
			{
				ID: "synthesize", Title: "Speak a narration segment", Description: "Speaks one narration segment with the voice named and stores the audio as a file the caller uploaded, giving the file, its length in milliseconds and how many characters were billed. Keyed: a retry with the same key gives the first answer and pays nothing.",
				Effect: connectors.EffectWrite, Key: "key",
				Args: json.RawMessage(`{"type":"object","properties":{
  "segment":` + SegmentSchema + `,
  "voice":{"type":"string","description":"The voice's id, from voices"},
  "format":{"type":"string","enum":["mp3","opus","wav"],"description":"The audio format; the type's own when left out"},
  "lexicon":{"type":"array","description":"Words said as written here wherever the segment has them","items":{"type":"object","properties":{"word":{"type":"string","description":"The word as written"},"say":{"type":"string","description":"How it is said"}},"required":["word","say"]}},
  "key":{"type":"string","description":"The call's idempotency key, e.g. the segment's hash"},
  "name":{"type":"string","description":"The file's name; the key's when left out"},
  "request":{"type":"string","description":"The caller's id for this call, given back in the result, so a caller knows an earlier call's answer"}},"required":["segment","voice","key"]}`),
				Result: json.RawMessage(`{"type":"object","properties":{
  "file":` + FileSchema + `,
  "durationMs":{"type":"integer","description":"How long the clip plays, in milliseconds"},
  "characters":{"type":"integer","description":"How many characters the provider billed"},
  "voice":{"type":"string","description":"The voice that spoke"},
  "provider":{"type":"string","description":"The connector type that spoke"},
  "hash":{"type":"string","description":"The hash of the SSML spoken with the voice, type and format, which names the clip"},
  "spokenAt":{"type":"string","description":"When the provider spoke it, RFC 3339; a retry gives the first call's"},
  "request":{"type":"string","description":"The request that asked for it; a retry answered from the ledger gives the first call's"}},"required":["file","durationMs","characters","voice","provider","hash"]}`),
				Examples: []connectors.Example{{
					Args:   json.RawMessage(`{"segment":{"id":"s1","spans":[{"text":"Drag this tab to the "},{"text":"right","emphasis":"strong"},{"text":" half."}]},"voice":"en-US-JennyNeural","key":"narrate-dock-s1"}`),
					Result: json.RawMessage(`{"file":{"id":"f-1","name":"narrate-dock-s1.mp3","size":14400,"contentType":"audio/mpeg"},"durationMs":2400,"characters":30,"voice":"en-US-JennyNeural","provider":"speech.azure","hash":"9b2f6c1e0a7d4c3b8e5f1a2d3c4b5a69"}`),
				}},
				Errors: []string{connectors.CodeInvalid, connectors.CodeNotFound, connectors.CodeNotSupported, connectors.CodeAuth, connectors.CodeRateLimited, connectors.CodeUnavailable, connectors.CodeRefused},
			},
			{
				ID: "voices", Title: "List voices", Description: "The voices the provider offers, in one language when one is named (en-US, or en for every English one), with the speaking styles each can take.",
				Effect: connectors.EffectRead,
				Args:   json.RawMessage(`{"type":"object","properties":{"language":{"type":"string","description":"Only voices of this language, e.g. en-US or en"}}}`),
				Result: json.RawMessage(`{"type":"object","properties":{"voices":{"type":"array","items":` + voiceSchema + `,"description":"The voices, by language then name"},"provider":{"type":"string","description":"The connector type"}},"required":["voices","provider"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"language":"en-US"}`),
					Result: json.RawMessage(`{"voices":[{"id":"en-US-JennyNeural","name":"Jenny","language":"en-US","gender":"female","styles":["cheerful","calm"]}],"provider":"speech.azure"}`)}},
				Errors: []string{connectors.CodeAuth, connectors.CodeRateLimited, connectors.CodeUnavailable},
			},
			{
				ID: "check", Title: "Check the connection", Description: "Whether the connection reaches the provider with its settings: lists its voices once.",
				Effect: connectors.EffectRead, Args: json.RawMessage(`{"type":"object","properties":{}}`),
				Result:   json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true; otherwise an error"},"voices":{"type":"integer","description":"How many voices it offers"}},"required":["ok"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true,"voices":412}`)}},
				Errors:   []string{connectors.CodeAuth, connectors.CodeUnavailable},
			},
		},
	}
}

// InLanguage tells whether a voice speaks a language as voices filters it:
// en-US matches en-US, en matches every en-*.
func InLanguage(v Voice, language string) bool {
	if language == "" {
		return true
	}
	l, want := strings.ToLower(v.Language), strings.ToLower(language)
	return l == want || strings.HasPrefix(l, want+"-")
}

// SortVoices orders voices by language then name.
func SortVoices(vs []Voice) {
	slices.SortFunc(vs, func(a, b Voice) int {
		if c := strings.Compare(a.Language, b.Language); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// Contribute registers speech.synthesize@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, source, []connectors.Contract{Contract()}, nil)
}
