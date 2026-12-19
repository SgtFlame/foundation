package speechtest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	recordsfiles "github.com/SgtFlame/foundation/backend/features/records/files"
	"github.com/SgtFlame/foundation/backend/features/speech"
	"github.com/SgtFlame/foundation/backend/features/speech/contracttest"
	"github.com/SgtFlame/foundation/backend/features/speech/speechtest"
)

func open(t *testing.T, s *speechtest.Server, files recordsfiles.Files) (contracttest.Caller, contracttest.Caller) {
	t.Helper()
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1, UserID: 7}}}
	sess, err := s.Impl(func() recordsfiles.Files { return files }).Open(ctx, adapter.Connection{ID: "c1", Type: speechtest.TypeID, Tenant: 1})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract, c.Operation = contract, op
			return sess.Call(c, op, raw)
		}
	}
	return mk(speech.ContractRef), mk(speechtest.ControlRef)
}

func TestMetadata(t *testing.T) {
	for _, c := range []connectors.Contract{speech.Contract(), speechtest.ControlContract()} {
		if p := connectors.CheckContract(c); len(p) > 0 {
			t.Fatal(c.ID, p)
		}
	}
	byRef := func(ref string) (connectors.Contract, bool) {
		for _, c := range []connectors.Contract{speech.Contract(), speechtest.ControlContract()} {
			if c.Ref() == ref {
				return c, true
			}
		}
		return connectors.Contract{}, false
	}
	if p := connectors.CheckType(speechtest.Type(), byRef); len(p) > 0 {
		t.Fatal(p)
	}
}

func TestContractSuite(t *testing.T) {
	files := recordsfiles.New(natsd.StartTest(t).JS())
	call, _ := open(t, speechtest.New(), files)
	contracttest.Run(t, call, contracttest.Options{Voice: "test-ada", Language: "en-US", Files: files, Tenant: 1})
}

// A style the voice has is spoken in Azure's dialect, faults fail the
// next calls, the state shows each call with its SSML, clear empties it.
func TestControl(t *testing.T) {
	files := recordsfiles.New(natsd.StartTest(t).JS())
	call, ctl := open(t, speechtest.New(), files)
	seg := map[string]any{"id": "s1", "style": "cheerful", "spans": []map[string]any{{"text": "Hello"}}}
	if _, err := ctl("fail", map[string]any{"operation": "synthesize", "kind": "rateLimited", "times": 2}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := call("synthesize", map[string]any{"segment": seg, "voice": "test-ada", "key": "k"}); contracttest.Code(err) != connectors.CodeRateLimited {
			t.Fatal(err)
		}
	}
	raw, err := call("synthesize", map[string]any{"segment": seg, "voice": "test-ada", "key": "k"})
	if err != nil {
		t.Fatal(err)
	}
	var s speech.Synthesized
	_ = json.Unmarshal(raw, &s)
	if s.DurationMs != 300 || s.File.ContentType != "audio/wav" || s.SpokenAt == "" {
		t.Fatalf("%s", raw)
	}
	raw, err = ctl("state", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Calls  []speechtest.Call
		Faults []any
	}
	_ = json.Unmarshal(raw, &st)
	if len(st.Calls) != 3 || st.Calls[0].Error != "rateLimited" || !strings.Contains(st.Calls[2].SSML, `style="cheerful"`) || st.Calls[2].Characters != 5 || len(st.Faults) != 0 {
		t.Fatalf("%s", raw)
	}
	if _, err := call("synthesize", map[string]any{"segment": seg, "voice": "test-ada", "key": "k", "format": "mp3"}); contracttest.Code(err) != connectors.CodeNotSupported {
		t.Fatal(err)
	}
	if _, err := ctl("clear", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	raw, _ = ctl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Calls) != 0 {
		t.Fatalf("%s", raw)
	}
}
