// Package speechtest is the Speech test server (forge 170k-4): a builtin
// connector type, speechtest.voice, implementing speech.synthesize@1 with
// three pretend voices that speak any narration as a quiet tone of about
// the length a person would take to say it (a WAV file), scripted through
// its own contract speechtest.control@1 (calls failing, the state back to
// new) and showing every call it answered with the SSML it was given, so
// guided lessons are narrated and tested without a provider. Like the
// other test servers it needs a connection (text to speech never lands
// here by default), and its state lives in the process serving the type.
package speechtest

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sync"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

// The test server's type and control contract.
const (
	TypeID     = "speechtest.voice"
	ControlID  = "speechtest.control"
	ControlRef = "speechtest.control@1"
	// MsPerChar is how long each character takes to say.
	MsPerChar = 55
	// MicrosPerChar is what the test server says a character costs, so
	// usage records show a price.
	MicrosPerChar = 16
	sampleRate    = 16000
)

func init() {
	speech.RegisterProfile(TypeID, speech.Profile{MicrosPerChar: MicrosPerChar, Currency: "USD"})
}

// Voices are the test server's voices.
var Voices = []speech.Voice{
	{ID: "test-ada", Name: "Ada", Language: "en-US", Gender: "female", Styles: []string{"calm", "cheerful"}},
	{ID: "test-bo", Name: "Bo", Language: "en-GB", Gender: "male"},
	{ID: "test-cy", Name: "Cy", Language: "sv-SE", Gender: "neutral"},
}

// Type is the test server's connector type.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{speech.ContractRef, ControlRef}, Source: connectors.SourceBuiltin,
		Settings: json.RawMessage(`{"type":"object","properties":{}}`),
		Meta:     connectors.Meta{Title: "Speech test server", Description: "A pretend text to speech provider: implements speech.synthesize@1 with three voices (Ada, en-US, with calm and cheerful styles; Bo, en-GB; Cy, sv-SE) that speak any narration as a quiet tone as long as saying it would take, in WAV; speechtest.control@1 fails calls and shows every call with its SSML. For tests and narrating guided lessons by hand without a provider.", Tags: []string{"speech", "tts", "test"}},
	}
}

// ControlContract is speechtest.control@1.
func ControlContract() connectors.Contract {
	ok := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","description":"Always true"}},"required":["ok"]}`)
	empty := json.RawMessage(`{"type":"object","properties":{}}`)
	return connectors.Contract{
		ID: ControlID, Version: 1,
		Meta: connectors.Meta{Title: "Speech test server control", Description: "Makes the Speech test server answer as a test needs: calls failing, the state back to new; and shows every call it answered with the SSML it spoke. For tests only.", Tags: []string{"speech", "test"}},
		Operations: []connectors.Operation{
			{
				ID: "fail", Title: "Fail the next calls", Description: "Makes the next times calls of a speech.synthesize operation fail with the error kind given (rateLimited and unavailable are retried by jobs).",
				Effect: connectors.EffectWrite,
				Args: json.RawMessage(`{"type":"object","properties":{
  "operation":{"type":"string","enum":["synthesize","voices"],"description":"The speech.synthesize operation"},
  "times":{"type":"integer","minimum":1,"description":"How many calls fail; once when left out"},
  "kind":{"type":"string","enum":["auth","invalid","rateLimited","unavailable","refused"],"description":"The error code; unavailable when left out"}},"required":["operation"]}`),
				Result: ok, Examples: []connectors.Example{{Args: json.RawMessage(`{"operation":"synthesize","kind":"rateLimited"}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors: []string{connectors.CodeInvalid},
			},
			{
				ID: "clear", Title: "Back to new", Description: "Removes the call log and the faults.",
				Effect: connectors.EffectWrite, Destructive: true, Args: empty, Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true}`)}},
			},
			{
				ID: "check", Title: "Check", Description: "Whether the connection reaches the test server: always ok.",
				Effect: connectors.EffectRead, Args: empty, Result: ok,
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true}`)}},
			},
			{
				ID: "state", Title: "Show the state", Description: "Every speech.synthesize call it answered, oldest first, with the voice, the key, the SSML spoken and the characters billed, and the faults still to happen.",
				Effect: connectors.EffectRead, Args: empty,
				Result: json.RawMessage(`{"type":"object","properties":{
  "calls":{"type":"array","description":"The calls it answered, oldest first","items":{"type":"object","properties":{
    "operation":{"type":"string","description":"The operation"},
    "voice":{"type":"string","description":"The voice, for synthesize"},
    "key":{"type":"string","description":"The call's key, for synthesize"},
    "ssml":{"type":"string","description":"The SSML spoken, for synthesize"},
    "characters":{"type":"integer","description":"The characters billed"},
    "error":{"type":"string","description":"The error code, when it failed"}},"required":["operation"]}},
  "faults":{"type":"array","description":"Faults still to happen","items":{"type":"object","properties":{"operation":{"type":"string","description":"The operation"},"times":{"type":"integer","description":"Calls left to fail"},"kind":{"type":"string","description":"The error code"}},"required":["operation"]}}},"required":["calls","faults"]}`),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"calls":[{"operation":"synthesize","voice":"test-ada","key":"k1","ssml":"<speak/>","characters":12}],"faults":[]}`)}},
			},
		},
	}
}

// Contribute registers the test server's type and control contract.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, TypeID, []connectors.Contract{ControlContract()}, []connectors.Type{Type()})
}

// Call is one speech.synthesize call the server answered.
type Call struct {
	Operation  string `json:"operation"`
	Voice      string `json:"voice,omitempty"`
	Key        string `json:"key,omitempty"`
	SSML       string `json:"ssml,omitempty"`
	Characters int    `json:"characters,omitempty"`
	Error      string `json:"error,omitempty"`
}

type fault struct {
	Operation string `json:"operation"`
	Times     int    `json:"times"`
	Kind      string `json:"kind"`
}

type state struct {
	calls  []Call
	faults map[string]*fault
}

// Server is the test server's state, per tenant and connection.
type Server struct {
	mu     sync.Mutex
	states map[string]*state
}

// New makes an empty test server.
func New() *Server { return &Server{states: map[string]*state{}} }

// Default is the test server the builtin adapter serves.
var Default = New()

func (s *Server) state(tenant uint64, conn string) *state {
	k := fmt.Sprintf("%d/%s", tenant, conn)
	x := s.states[k]
	if x == nil {
		x = &state{faults: map[string]*fault{}}
		s.states[k] = x
	}
	return x
}

// Calls are the synthesize and voices calls a connection's server answered.
func (s *Server) Calls(tenant uint64, conn string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.state(tenant, conn).calls...)
}

// Impl is the adapter implementation, keeping clips in files.
func (s *Server) Impl(files func() recordsfiles.Files) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		return &session{s: s, tenant: ctx.Tenant(), conn: conn.ID, files: files}, nil
	}}
}

// Options are adapter options serving only the test server, for tests.
func (s *Server) Options(name string, files func() recordsfiles.Files) adapter.Options {
	return adapter.Options{Name: name, Types: []connectors.Type{Type()}, Contracts: []connectors.Contract{speech.Contract(), ControlContract()}, Impls: []adapter.Impl{s.Impl(files)}}
}

type session struct {
	s      *Server
	tenant uint64
	conn   string
	files  func() recordsfiles.Files
}

func (x *session) Close() error { return nil }

func (x *session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	x.s.mu.Lock()
	st := x.s.state(x.tenant, x.conn)
	if ctx.Contract == ControlRef {
		defer x.s.mu.Unlock()
		return control(st, op, args)
	}
	c := Call{Operation: op}
	var err error
	if f := st.faults[op]; f != nil {
		if f.Times--; f.Times <= 0 {
			delete(st.faults, op)
		}
		err = connectors.Errorf(f.Kind, "the Speech test server was told to fail %s", op)
	}
	x.s.mu.Unlock()
	var out json.RawMessage
	if err == nil {
		out, err = x.call(ctx, op, args, &c)
	}
	if err != nil {
		if ce, ok := err.(*connectors.Error); ok {
			c.Error = ce.Code
		} else {
			c.Error = "error"
		}
	}
	x.s.mu.Lock()
	st.calls = append(st.calls, c)
	x.s.mu.Unlock()
	return out, err
}

func (x *session) call(ctx adapter.Context, op string, args json.RawMessage, c *Call) (json.RawMessage, error) {
	switch op {
	case "check":
		return json.Marshal(map[string]any{"ok": true, "voices": len(Voices)})
	case "voices":
		var a speech.VoicesArgs
		_ = json.Unmarshal(args, &a)
		out := []speech.Voice{}
		for _, v := range Voices {
			if speech.InLanguage(v, a.Language) {
				out = append(out, v)
			}
		}
		speech.SortVoices(out)
		return json.Marshal(speech.Voices{Voices: out, Provider: TypeID})
	case "synthesize":
		p, err := speech.Prepare(args, TypeID, ssml.DialectAzure, Voices, []string{speech.FormatWAV})
		if err != nil {
			return nil, err
		}
		c.Voice, c.Key, c.SSML, c.Characters = p.Voice.ID, p.Args.Key, p.SSML, p.Characters
		ms := Duration(p.Args.Segment)
		return speech.Store(ctx, x.files(), p, TypeID, Tone(ms), ms)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "speechtest.voice has no operation %q", op)
}

// Duration is how long the test server's voices take to say a segment:
// MsPerChar a character, plus its pauses, at least 300 ms.
func Duration(s ssml.Segment) int {
	ms := ssml.Characters(s) * MsPerChar
	for _, sp := range s.Spans {
		ms += sp.BreakMs
	}
	return max(ms, 300)
}

// Tone is a WAV file of a quiet 440 Hz tone ms long (16 kHz, 16-bit mono).
func Tone(ms int) []byte {
	n := sampleRate * ms / 1000
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + n*2))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(uint32(sampleRate))
	w(uint32(sampleRate * 2))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(n * 2))
	for i := 0; i < n; i++ {
		w(int16(1500 * math.Sin(2*math.Pi*440*float64(i)/sampleRate)))
	}
	return b.Bytes()
}

func control(st *state, op string, args json.RawMessage) (json.RawMessage, error) {
	ok := json.RawMessage(`{"ok":true}`)
	switch op {
	case "check":
		return ok, nil
	case "clear":
		st.calls, st.faults = nil, map[string]*fault{}
		return ok, nil
	case "fail":
		var f fault
		if err := json.Unmarshal(args, &f); err != nil || (f.Operation != "synthesize" && f.Operation != "voices") {
			return nil, connectors.Errorf(connectors.CodeInvalid, "fail names synthesize or voices")
		}
		if f.Times <= 0 {
			f.Times = 1
		}
		if f.Kind == "" {
			f.Kind = connectors.CodeUnavailable
		}
		st.faults[f.Operation] = &f
		return ok, nil
	case "state":
		faults := []fault{}
		for _, f := range st.faults {
			faults = append(faults, *f)
		}
		calls := st.calls
		if calls == nil {
			calls = []Call{}
		}
		return json.Marshal(map[string]any{"calls": calls, "faults": faults})
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "speechtest.control has no operation %q", op)
}
