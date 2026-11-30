package drive_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/docs/drive"
	"github.com/SgtFlame/foundation/backend/features/docs/drive/drivetest"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records"
)

type stored struct {
	user        uint64
	name, ctype string
	body        []byte
}

type store struct{ files []stored }

func (s *store) Put(_ context.Context, tenant, user uint64, name, contentType string, r io.Reader, max int64) (records.FileRef, error) {
	b, _ := io.ReadAll(r)
	s.files = append(s.files, stored{user, name, contentType, b})
	return records.FileRef{ID: "f-1", Name: name, Size: int64(len(b)), ContentType: contentType}, nil
}

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: drive.ContractRef, Operation: op, Connection: "c1", Log: logging.In("drive-test"),
		Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1, UserID: 7}}}
}

func open(t *testing.T, url, token string, st *store) func(op string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"accessToken": token})
	s, err := drive.Impl(drive.Options{Base: url + "/drive/v3", Files: func() drive.Store { return st }}).Open(ctxFor(""), adapter.Connection{ID: "c1", Type: drive.TypeID, Tenant: 1, Settings: raw})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		a, _ := json.Marshal(args)
		return s.Call(ctxFor(op), op, a)
	}
}

func code(err error) string {
	if e := connectors.AsError(err); e != nil {
		return e.Code
	}
	return ""
}

const doc = "application/vnd.google-apps.document"

// The contract and type pass Foundation's metadata check.
func TestChecks(t *testing.T) {
	if p := connectors.CheckContract(drive.Contract()); len(p) > 0 {
		t.Fatalf("contract: %v", p)
	}
	if p := connectors.CheckType(drive.Type(), func(ref string) (connectors.Contract, bool) { return drive.Contract(), ref == drive.ContractRef }); len(p) > 0 {
		t.Fatalf("type: %v", p)
	}
}

// Listing pages through cursors, newest first, only documents not in the
// trash; a query narrows by title; an export lands in the store as the
// caller's upload; the errors are the contract's.
func TestDrive(t *testing.T) {
	d := drivetest.New("tok", "ana@example.test")
	d.PageSize = 2
	d.Add(
		drivetest.File{ID: "a", Name: "Team handbook", MimeType: doc, Modified: "2026-11-20T09:00:00Z", Docx: []byte("PK-handbook")},
		drivetest.File{ID: "b", Name: "Budget", MimeType: "application/vnd.google-apps.spreadsheet", Modified: "2026-11-21T09:00:00Z"},
		drivetest.File{ID: "c", Name: "Onboarding notes", MimeType: doc, Modified: "2026-11-22T09:00:00Z", Docx: []byte("PK-notes")},
		drivetest.File{ID: "d", Name: "Old plan", MimeType: doc, Modified: "2026-11-23T09:00:00Z", Trashed: true},
		drivetest.File{ID: "e", Name: "Release checklist", MimeType: doc, Modified: "2026-11-19T09:00:00Z"},
	)
	srv := httptest.NewServer(d)
	defer srv.Close()
	st := &store{}
	call := open(t, srv.URL, "tok", st)

	var names []string
	cursor := ""
	for pages := 0; ; pages++ {
		raw, err := call("list", map[string]any{"cursor": cursor})
		if err != nil || pages > 3 {
			t.Fatalf("list: %v", err)
		}
		var page drive.ListResult
		_ = json.Unmarshal(raw, &page)
		for _, f := range page.Files {
			names = append(names, f.Name)
		}
		if cursor = page.Cursor; cursor == "" {
			break
		}
	}
	if got, _ := json.Marshal(names); string(got) != `["Onboarding notes","Team handbook","Release checklist"]` {
		t.Fatalf("listed %s", got)
	}
	raw, _ := call("list", map[string]any{"query": "hand"})
	if string(raw) != `{"files":[{"id":"a","name":"Team handbook","modified":"2026-11-20T09:00:00Z"}],"cursor":""}` {
		t.Fatalf("query: %s", raw)
	}

	raw, err := call("exportDocx", map[string]any{"fileId": "a"})
	var ex drive.Exported
	_ = json.Unmarshal(raw, &ex)
	if err != nil || ex.Name != "Team handbook" || ex.Modified != "2026-11-20T09:00:00Z" || ex.File.ID != "f-1" {
		t.Fatalf("export: %s %v", raw, err)
	}
	if len(st.files) != 1 || st.files[0].user != 7 || st.files[0].name != "Team handbook.docx" || st.files[0].ctype != drive.DocxType || string(st.files[0].body) != "PK-handbook" {
		t.Fatalf("stored %+v", st.files)
	}
	if raw, err := call("check", map[string]any{}); err != nil || string(raw) != `{"account":"ana@example.test","ok":true}` {
		t.Fatalf("check: %s %v", raw, err)
	}

	if _, err := call("exportDocx", map[string]any{"fileId": "b"}); code(err) != connectors.CodeInvalid {
		t.Fatalf("a spreadsheet: %v", err)
	}
	if _, err := call("exportDocx", map[string]any{"fileId": "zz"}); code(err) != connectors.CodeNotFound {
		t.Fatalf("missing: %v", err)
	}
	d.FailOnce("/drive/v3/files/c/export", 429)
	if _, err := call("exportDocx", map[string]any{"fileId": "c"}); code(err) != connectors.CodeRateLimited || !connectors.AsError(err).Retryable() {
		t.Fatalf("rate limited: %v", err)
	}
	d.FailOnce("/drive/v3/files", 503)
	if _, err := call("list", map[string]any{}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	d.Expire()
	if _, err := call("list", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
}
