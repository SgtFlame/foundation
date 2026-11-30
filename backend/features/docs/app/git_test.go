package docsapp_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/git/gittest"
)

// gitWorld is the Git test server behind the git nodes, as the dispatcher
// would call it: every connection is its own repository.
type gitWorld struct {
	mu   sync.Mutex
	s    *gittest.Server
	sess map[string]adapter.Session
}

func newGitWorld() *gitWorld {
	return &gitWorld{s: gittest.New(nil), sess: map[string]adapter.Session{}}
}

func (w *gitWorld) session(a features.ServiceArgs, conn string) (adapter.Session, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s, ok := w.sess[conn]; ok {
		return s, nil
	}
	ctx := adapter.Context{Context: context.Background(), Args: a, Connection: conn}
	s, err := w.s.Impl().Open(ctx, adapter.Connection{ID: conn, Type: gittest.TypeID, Tenant: a.Principal.TenantID, Settings: json.RawMessage(`{}`)})
	if err != nil {
		return nil, err
	}
	w.sess[conn] = s
	return s, nil
}

func (w *gitWorld) call(a features.ServiceArgs, c connectors.Call) (json.RawMessage, *connectors.Error) {
	sess, err := w.session(a, c.Connection)
	if err == nil {
		var out json.RawMessage
		out, err = sess.Call(adapter.Context{Context: a.Context(), Args: a, Contract: c.Contract, Operation: c.Operation, Connection: c.Connection}, c.Operation, c.Args)
		if err == nil {
			return out, nil
		}
	}
	if e, ok := err.(*connectors.Error); ok {
		return nil, e
	}
	return nil, connectors.Errorf(connectors.CodeUnavailable, "%v", err)
}

// read is a file's text at a ref.
func (w *gitWorld) read(t *testing.T, a features.ServiceArgs, conn, ref, path string) string {
	t.Helper()
	sess, err := w.session(a, conn)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sess.Call(adapter.Context{Context: context.Background(), Args: a, Connection: conn}, "readFile", json.RawMessage(`{"ref":"`+ref+`","path":"`+path+`"}`))
	if err != nil {
		t.Fatalf("%s at %s: %v", path, ref, err)
	}
	var f struct{ Content, Encoding string }
	_ = json.Unmarshal(raw, &f)
	return f.Content
}

// A page published to a Hugo site (35f-1): its bundle committed as a draft
// under the site's content folder on its own branch, and a draft pull
// request opened.
func TestPublishHugo(t *testing.T) {
	s := newStack(t)
	page := s.create("", "The Ruined Keep")
	if s.page(page) == nil { // settled, as a person opening it would see it
		t.Fatal("no page")
	}
	out := s.call("fn-docs-publishHugo", cognition.Values{"page": page, "connection": "site", "root": "www/content/castles", "description": "A poem"})
	if e, _ := out["error"].(string); e != "" {
		t.Fatalf("publish: %s", e)
	}
	folder, _ := out["folder"].(string)
	if !strings.HasSuffix(folder, "-the-ruined-keep") || out["branch"] != "docs/"+folder || out["number"] == nil {
		t.Fatalf("out = %v", out)
	}
	index := s.git.read(t, s.args(), "site", "docs/"+folder, "www/content/castles/"+folder+"/index.md")
	if !strings.Contains(index, "title: \"The Ruined Keep\"") || !strings.Contains(index, "draft: true") || !strings.Contains(index, `description: "A poem"`) {
		t.Fatalf("index.md:\n%s", index)
	}
	// Someone who may not read the page publishes nothing
	if out := s.callAs(person(99), "fn-docs-publishHugo", cognition.Values{"page": page, "connection": "site", "root": "www"}); out["error"] == nil || out["error"] == "" {
		t.Fatalf("a stranger published: %v", out)
	}
}

// Docs as code (35f-2): a page and its subpages committed as Markdown
// files in folders under docs/, with a draft pull request.
func TestPublishFolder(t *testing.T) {
	s := newStack(t)
	manual := s.create("", "User Manual")
	install := s.create(manual, "Install")
	s.write(install, "Run the installer.")
	s.create(install, "On Linux")
	s.create(manual, "Configure")
	if s.page(manual) == nil {
		t.Fatal("no page")
	}
	out := s.call("fn-docs-publishFolder", cognition.Values{"page": manual, "connection": "docs", "root": "docs"})
	if e, _ := out["error"].(string); e != "" {
		t.Fatalf("publish: %s", e)
	}
	if out["folder"] != "user-manual" || out["branch"] != "docs/user-manual" {
		t.Fatalf("out = %v", out)
	}
	for path, want := range map[string]string{
		"docs/user-manual/index.md":            "# User Manual",
		"docs/user-manual/install/index.md":    "Run the installer.",
		"docs/user-manual/install/on-linux.md": "# On Linux",
		"docs/user-manual/configure.md":        "# Configure",
	} {
		if got := s.git.read(t, s.args(), "docs", "docs/user-manual", path); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}
