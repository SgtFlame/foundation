package hugo

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

func TestWrite(t *testing.T) {
	doc, err := prosemirror.Parse([]byte(`{"type":"doc","content":[
		{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"The keep"}]},
		{"type":"paragraph","content":[{"type":"text","text":"Stone "},{"type":"text","text":"cold","marks":[{"type":"insertion"}]},{"type":"text","text":"walls."}]},
		{"type":"image","attrs":{"src":"data:image/png;base64,iVBORw0KGgo=","alt":"map"}},
		{"type":"image","attrs":{"src":"https://example.com/far.png","alt":"far"}},
		{"type":"image","attrs":{"src":"/api/v1/records/files/x","alt":"here"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 11, 29, 21, 5, 0, 0, time.FixedZone("CST", -6*3600))
	b := Write(doc, Meta{Title: `The Ruined "Keep" — Ébauche`, Author: "Tony", Description: "A poem", Date: date})
	if b.Dir != "20261129-the-ruined-keep-ebauche" {
		t.Fatalf("dir %q", b.Dir)
	}
	if len(b.Files) != 2 || b.Files[1].Path != b.Dir+"/image-1.png" {
		t.Fatalf("files %+v", b.Files)
	}
	index := string(b.Files[0].Data)
	want := "---\ntitle: \"The Ruined \\\"Keep\\\" — Ébauche\"\nauthor: \"Tony\"\ndate: 2026-11-29T21:05:00-06:00\ndescription: \"A poem\"\ndraft: true\n---\n\n## The keep\n\nStone walls.\n"
	if !strings.HasPrefix(index, want) {
		t.Fatalf("index.md:\n%s", index)
	}
	if !strings.Contains(index, "![map](image-1.png)") || !strings.Contains(index, "![far](https://example.com/far.png)") || strings.Contains(index, "/api/v1") {
		t.Fatalf("pictures:\n%s", index)
	}
	if len(b.Warnings) != 1 {
		t.Fatalf("warnings %v", b.Warnings)
	}
	z, err := b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	r, _ := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if len(r.File) != 2 || r.File[0].Name != b.Dir+"/index.md" {
		t.Fatalf("zip %v", r.File)
	}
	c := b.Changes("/www/content/castles/")
	if c[0]["path"] != "www/content/castles/"+b.Dir+"/index.md" || c[1]["encoding"] != "base64" || c[1]["content"] != "iVBORw0KGgo=" {
		t.Fatalf("changes %v", c)
	}
	if Slug("  ") != "page" || Slug("A--b__c") != "a-b-c" {
		t.Fatal(Slug("A--b__c"))
	}
}
