package epub

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

func pngURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func doc(t *testing.T, s string) prosemirror.Node {
	t.Helper()
	var n prosemirror.Node
	if err := json.Unmarshal([]byte(s), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func book(t *testing.T) Book {
	img := pngURL(t)
	first := doc(t, `{"type":"doc","content":[
		{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Start & go"}]},
		{"type":"paragraph","content":[{"type":"text","text":"See "},{"type":"text","text":"the site","marks":[{"type":"link","attrs":{"href":"https://example.com"}}]},
			{"type":"footnote","content":[{"type":"text","text":"A note."}]},{"type":"text","text":" and "},
			{"type":"text","text":"bad","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]},
		{"type":"image","attrs":{"src":"`+img+`","alt":"red"}},
		{"type":"image","attrs":{"src":"https://example.com/far.png","alt":"far"}},
		{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Table"}]},
		{"type":"table","content":[{"type":"tableRow","content":[
			{"type":"tableHeader","attrs":{"colspan":2},"content":[{"type":"paragraph","content":[{"type":"text","text":"H"}]}]}]},
			{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]},
			{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]}]}]}`)
	second := doc(t, `{"type":"doc","content":[
		{"type":"paragraph","content":[{"type":"text","text":"kept","marks":[{"type":"deletion","attrs":{"author":"u"}}]},{"type":"text","text":"added","marks":[{"type":"insertion","attrs":{"author":"u"}}]}]},
		{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one\u0001"}]}]}]}]}`)
	return Book{
		Title: "A <book>", Author: "Ann", ID: "page-1",
		Chapters: []Chapter{{Title: "First", Doc: first}, {Title: "Second", Doc: second}},
		Modified: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
	}
}

func TestWriteChecks(t *testing.T) {
	w, err := Write(book(t))
	if err != nil {
		t.Fatal(err)
	}
	if p := Check(w.Bytes); len(p) > 0 {
		t.Fatalf("problems: %v", p)
	}
	if len(w.Warnings) != 1 || !strings.Contains(w.Warnings[0], "picture") {
		t.Errorf("warnings %v", w.Warnings)
	}
	z, _ := zip.NewReader(bytes.NewReader(w.Bytes), int64(len(w.Bytes)))
	all := ""
	images := 0
	for _, f := range z.File {
		rc, _ := f.Open()
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, ".png") {
			images++
		}
		if strings.HasSuffix(f.Name, ".xhtml") || strings.HasSuffix(f.Name, ".opf") {
			all += b.String()
		}
	}
	if images != 1 {
		t.Errorf("%d images", images)
	}
	for _, want := range []string{`<img src="images/img1.png" alt="red"/>`, `epub:type="noteref"`, `colspan="2"`, "Start &amp; go", "A &lt;book&gt;", `href="https://example.com"`, ">kept<"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, not := range []string{"javascript:", "far.png", "added", "\x01"} {
		if strings.Contains(all, not) {
			t.Errorf("holds %q", not)
		}
	}
}

func TestCheckCatches(t *testing.T) {
	w, err := Write(book(t))
	if err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(w.Bytes), int64(len(w.Bytes)))
	rewrite := func(skip string, extra map[string]string, storeFirst bool) []byte {
		var out bytes.Buffer
		zw := zip.NewWriter(&out)
		for i, f := range z.File {
			if f.Name == skip {
				continue
			}
			rc, _ := f.Open()
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			rc.Close()
			method := zip.Deflate
			if i == 0 && storeFirst {
				method = zip.Store
			}
			fw, _ := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: method})
			_, _ = fw.Write(b.Bytes())
		}
		for name, s := range extra {
			fw, _ := zw.Create(name)
			_, _ = fw.Write([]byte(s))
		}
		zw.Close()
		return out.Bytes()
	}
	var chapter string
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, ".xhtml") && !strings.Contains(f.Name, "nav") {
			chapter = f.Name
			break
		}
	}
	for name, raw := range map[string][]byte{
		"compressed mimetype": rewrite("", nil, false),
		"missing chapter":     rewrite(chapter, nil, true),
		"unlisted file":       rewrite("", map[string]string{"OEBPS/extra.txt": "x"}, true),
		"not a zip":           []byte("nope"),
	} {
		if p := Check(raw); len(p) == 0 {
			t.Errorf("%s: no problems found", name)
		}
	}
}

func TestDumpBook(t *testing.T) {
	out := os.Getenv("EPUB_DUMP")
	if out == "" {
		t.Skip("set EPUB_DUMP to a path to write the test book")
	}
	w, err := Write(book(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, w.Bytes, 0o644); err != nil {
		t.Fatal(err)
	}
}
