// Package hugo writes a document as a Hugo page bundle (forge 35f-1): a
// folder named YYYYMMDD-slug holding index.md, with YAML front matter and
// the document as Markdown, and its pictures beside it. It reads nothing
// and writes nothing: the caller zips the files or commits them.
package hugo

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"golang.org/x/text/unicode/norm"
)

// Meta is what the front matter says.
type Meta struct {
	Title       string
	Author      string
	Description string
	Tags        []string
	Date        time.Time
	// Draft is always written true unless Publish is set: a bundle is
	// previewed with hugo serve -D and taken out of draft by hand (the
	// user, 2026-11-27)
	Publish bool
	// Slug names the folder after its date; made from the title when empty
	Slug string
}

// File is one file of the bundle, its path under the bundle's folder's parent.
type File struct {
	Path string
	Data []byte
}

// Bundle is a page bundle.
type Bundle struct {
	// Dir is the bundle's folder, YYYYMMDD-slug
	Dir      string
	Files    []File
	Warnings []string
}

var imageExt = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/svg+xml": "svg"}

// Write makes doc's bundle. Pictures held in the document (data URLs)
// become files beside index.md; pictures on other sites stay links; any
// other picture (one only the server serves) is left out with a warning.
func Write(doc prosemirror.Node, m Meta) Bundle {
	date := m.Date
	if date.IsZero() {
		date = time.Now()
	}
	slug := m.Slug
	if slug == "" {
		slug = Slug(m.Title)
	} else {
		slug = Slug(slug)
	}
	b := Bundle{Dir: date.Format("20060102") + "-" + slug}
	body, files, warnings := Markdown(doc, b.Dir)
	b.Files, b.Warnings = files, warnings
	var fm strings.Builder
	fm.WriteString("---\n")
	fm.WriteString("title: " + quote(m.Title) + "\n")
	if m.Author != "" {
		fm.WriteString("author: " + quote(m.Author) + "\n")
	}
	fm.WriteString("date: " + date.Format(time.RFC3339) + "\n")
	if m.Description != "" {
		fm.WriteString("description: " + quote(m.Description) + "\n")
	}
	if len(m.Tags) > 0 {
		fm.WriteString("tags:\n")
		for _, t := range m.Tags {
			fm.WriteString("  - " + quote(t) + "\n")
		}
	}
	fmt.Fprintf(&fm, "draft: %v\n", !m.Publish)
	fm.WriteString("---\n\n")
	index := File{Path: b.Dir + "/index.md", Data: []byte(fm.String() + strings.TrimSpace(body) + "\n")}
	b.Files = append([]File{index}, b.Files...)
	return b
}

// Markdown is doc as Markdown with suggestions rejected, its pictures
// held in the document (data URLs) as files image-<n>.<ext> in dir (linked
// by their names), other sites' pictures kept as links, and any other
// picture (one only the server serves) left out with a warning.
func Markdown(doc prosemirror.Node, dir string) (string, []File, []string) {
	var files []File
	var warnings []string
	warned := map[string]bool{}
	warn := func(s string) {
		if !warned[s] {
			warned[s] = true
			warnings = append(warnings, s)
		}
	}
	images := 0
	var walk func(n prosemirror.Node) prosemirror.Node
	walk = func(n prosemirror.Node) prosemirror.Node {
		if n.Type == "image" {
			src, _ := n.Attrs["src"].(string)
			attrs := map[string]any{}
			for k, v := range n.Attrs {
				attrs[k] = v
			}
			switch ct, data, ok := dataURL(src); {
			case ok && imageExt[ct] != "":
				images++
				name := fmt.Sprintf("image-%d.%s", images, imageExt[ct])
				files = append(files, File{Path: dir + "/" + name, Data: data})
				attrs["src"] = name
			case strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://"):
			default:
				warn("left out a picture that only this server serves")
				return prosemirror.Node{Type: "text", Text: " "}
			}
			n.Attrs = attrs
			return n
		}
		if len(n.Content) > 0 {
			kids := make([]prosemirror.Node, len(n.Content))
			for i, k := range n.Content {
				kids[i] = walk(k)
			}
			n.Content = kids
		}
		return n
	}
	return prosemirror.Markdown(walk(prosemirror.RejectSuggestions(doc))), files, warnings
}

// Zip is the bundle as a zip of its folder.
func (b Bundle) Zip() ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, f := range b.Files {
		w, err := z.Create(f.Path)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Changes are the bundle's files as Commit files' changes under root
// (such as www/content/castles), text as text and pictures as base64.
func (b Bundle) Changes(root string) []map[string]any {
	root = strings.Trim(root, "/")
	out := make([]map[string]any, 0, len(b.Files))
	for _, f := range b.Files {
		path := f.Path
		if root != "" {
			path = root + "/" + path
		}
		if strings.HasSuffix(f.Path, ".md") {
			out = append(out, map[string]any{"path": path, "content": string(f.Data), "encoding": "text"})
			continue
		}
		out = append(out, map[string]any{"path": path, "content": base64.StdEncoding.EncodeToString(f.Data), "encoding": "base64"})
	}
	return out
}

var dashes = regexp.MustCompile(`-+`)

// Slug is a title as a folder name: lower case letters and digits joined
// by single dashes, accents dropped, at most 60 characters.
func Slug(title string) string {
	var s strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(title)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			s.WriteRune(r)
		default:
			s.WriteRune('-')
		}
	}
	out := strings.Trim(dashes.ReplaceAllString(s.String(), "-"), "-")
	if len(out) > 60 {
		out = strings.TrimRight(out[:60], "-")
	}
	if out == "" {
		out = "page"
	}
	return out
}

// quote is a YAML double-quoted string.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", "", "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

func dataURL(s string) (string, []byte, bool) {
	if !strings.HasPrefix(s, "data:") {
		return "", nil, false
	}
	head, payload, ok := strings.Cut(strings.TrimPrefix(s, "data:"), ",")
	if !ok || !strings.HasSuffix(head, ";base64") {
		return "", nil, false
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, false
	}
	return strings.TrimSuffix(head, ";base64"), data, true
}
