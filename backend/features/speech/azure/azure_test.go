package azure_test

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/speech/azure"
	"github.com/SgtFlame/foundation/backend/features/speech/contracttest"
)

// standIn answers as Azure's text to speech REST API does: the voices
// list and v1, which takes well-formed SSML naming a listed voice and
// answers audio in the format asked for; a wrong key is 401, and status
// makes the next answer that status.
type standIn struct {
	mu     sync.Mutex
	ssml   []string
	status int
	lists  int
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("Ocp-Apim-Subscription-Key") != "k3y" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.status != 0 {
		http.Error(w, "nope", s.status)
		s.status = 0
		return
	}
	switch r.URL.Path {
	case "/cognitiveservices/voices/list":
		s.lists++
		_, _ = io.WriteString(w, `[
 {"ShortName":"en-US-JennyNeural","DisplayName":"Jenny","Locale":"en-US","Gender":"Female","StyleList":["cheerful","calm"],"VoiceType":"Neural"},
 {"ShortName":"en-GB-RyanNeural","DisplayName":"Ryan","Locale":"en-GB","Gender":"Male","VoiceType":"Neural"},
 {"ShortName":"sv-SE-SofieNeural","DisplayName":"Sofie","Locale":"sv-SE","Gender":"Female","VoiceType":"Neural"}]`)
	case "/cognitiveservices/v1":
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != "application/ssml+xml" || xml.Unmarshal(body, new(struct{ XMLName xml.Name })) != nil || !strings.Contains(string(body), `name="en-US-JennyNeural"`) {
			http.Error(w, "bad ssml", http.StatusBadRequest)
			return
		}
		s.ssml = append(s.ssml, string(body))
		switch r.Header.Get("X-Microsoft-OutputFormat") {
		case "audio-24khz-48kbitrate-mono-mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 6000)) // one second at 48 kbit/s
		case "riff-24khz-16bit-mono-pcm":
			_, _ = w.Write(make([]byte, 44+48000))
		default:
			http.Error(w, "format", http.StatusBadRequest)
		}
	default:
		http.NotFound(w, r)
	}
}

func open(t *testing.T, base, key string, files recordsfiles.Files) contracttest.Caller {
	t.Helper()
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1, UserID: 7}}}
	settings, _ := json.Marshal(azure.Settings{Region: "eastus", Key: key, Endpoint: base})
	sess, err := azure.Impl(azure.Options{Files: func() recordsfiles.Files { return files }}).Open(ctx, adapter.Connection{ID: "c1", Type: azure.TypeID, Tenant: 1, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		c := ctx
		c.Contract, c.Operation = speech.ContractRef, op
		return sess.Call(c, op, raw)
	}
}

func TestMetadata(t *testing.T) {
	byRef := func(ref string) (connectors.Contract, bool) { return speech.Contract(), ref == speech.ContractRef }
	if p := connectors.CheckType(azure.Type(), byRef); len(p) > 0 {
		t.Fatal(p)
	}
}

func TestContractSuite(t *testing.T) {
	s := &standIn{}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	files := recordsfiles.New(natsd.StartTest(t).JS())
	call := open(t, srv.URL, "k3y", files)
	contracttest.Run(t, call, contracttest.Options{Voice: "en-US-JennyNeural", Language: "en-US", Files: files, Tenant: 1})
	if s.lists != 1 {
		t.Fatalf("the voices list was read %d times, not once", s.lists)
	}
}

// Styles the voice lists are spoken with mstts, durations follow the
// format, and Azure's refusals become the contract's error codes.
func TestAzure(t *testing.T) {
	s := &standIn{}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	files := recordsfiles.New(natsd.StartTest(t).JS())
	call := open(t, srv.URL, "k3y", files)
	seg := map[string]any{"id": "s1", "style": "cheerful", "spans": []map[string]any{{"text": "Welcome"}}}
	for format, ms := range map[string]int{"mp3": 1000, "wav": 1000} {
		raw, err := call("synthesize", map[string]any{"segment": seg, "voice": "en-US-JennyNeural", "key": "k-" + format, "format": format})
		if err != nil {
			t.Fatal(format, err)
		}
		var out speech.Synthesized
		_ = json.Unmarshal(raw, &out)
		if out.DurationMs != ms || out.Provider != azure.TypeID {
			t.Fatalf("%s: %s", format, raw)
		}
	}
	if last := s.ssml[len(s.ssml)-1]; !strings.Contains(last, `<mstts:express-as style="cheerful">`) || !strings.Contains(last, `xmlns:mstts=`) {
		t.Fatal(last)
	}
	for status, code := range map[int]string{429: connectors.CodeRateLimited, 400: connectors.CodeInvalid, 503: connectors.CodeUnavailable} {
		s.mu.Lock()
		s.status = status
		s.mu.Unlock()
		if _, err := call("synthesize", map[string]any{"segment": seg, "voice": "en-US-JennyNeural", "key": "k"}); contracttest.Code(err) != code {
			t.Fatalf("%d: %v", status, err)
		}
	}
	if _, err := open(t, srv.URL, "wrong", files)("voices", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
	if _, err := azure.Open(adapter.Connection{Settings: json.RawMessage(`{"region":"eastus","key":"k","endpoint":"http://example.com"}`)}, azure.Options{}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatal(err)
	}
}
