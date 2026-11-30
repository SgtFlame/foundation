package docs

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/docx"
	"github.com/SgtFlame/foundation/backend/features/text/epub"
	"github.com/SgtFlame/foundation/backend/features/text/hugo"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// EntityComment is the comment entity type's id.
const EntityComment = "docsComment"

// MaxExportBytes caps a page's export (forge 35d-1): it travels to the
// browser as a data URL.
const MaxExportBytes = 24 << 20

// Export formats (forge 35d-1). PDF is the editor's print, in the browser.
const (
	FormatDocx     = "docx"
	FormatMarkdown = "markdown"
	FormatEPUB     = "epub"
	// FormatHugo is a Hugo page bundle (forge 35f-1): a zip of the folder
	// YYYYMMDD-slug with index.md, always a draft, and its pictures
	FormatHugo = "hugo"
)

// Exported is a page written as a file.
type Exported struct {
	Name        string
	ContentType string
	Bytes       []byte
	Warnings    []string
	// Bundle is a Hugo export's bundle, for Commit files
	Bundle *hugo.Bundle
}

// HugoOptions are a Hugo export's front matter beyond the page's title.
type HugoOptions struct {
	Description string
	Tags        []string
	Slug        string
}

// DataURL is the file as a data URL, for ui.download.
func (e Exported) DataURL() string {
	return "data:" + e.ContentType + ";base64," + base64.StdEncoding.EncodeToString(e.Bytes)
}

// Export writes a page as the caller reads it (forge 35d-1): a Word
// document with its open comments, Markdown, or an EPUB book holding the
// page and, with subpages, every subpage the caller may read, in the
// tree's order. Suggestions are rejected in every format, as the derived
// text reads them.
func (d Deps) Export(args features.ServiceArgs, pageID, format string, subpages bool) (Exported, error) {
	return d.ExportWith(args, pageID, format, subpages, HugoOptions{})
}

// ExportWith is Export with a Hugo bundle's front matter.
func (d Deps) ExportWith(args features.ServiceArgs, pageID, format string, subpages bool, h HugoOptions) (Exported, error) {
	page, file, err := d.pageAndFile(args, pageID, "read")
	if err != nil {
		return Exported{}, err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return Exported{}, fmt.Errorf("the page's document cannot be read")
	}
	title := strings.TrimSpace(fmt.Sprint(page["title"]))
	if title == "" || title == "<nil>" {
		title = "Untitled"
	}
	name := fileName(title)
	var out Exported
	switch format {
	case FormatMarkdown, "md":
		doc, err := prosemirror.Parse(raw)
		if err != nil {
			return Exported{}, fmt.Errorf("the page's document cannot be read")
		}
		md := prosemirror.Markdown(prosemirror.RejectSuggestions(doc))
		out = Exported{Name: name + ".md", ContentType: "text/markdown; charset=utf-8", Bytes: []byte(md)}
	case FormatDocx, "word":
		w, err := docx.Write(raw, docx.Options{Title: title, Author: d.userName(args, args.Principal.UserID), Comments: d.wordComments(args, pageID)})
		if err != nil {
			return Exported{}, fmt.Errorf("the page cannot be written as a Word document: %v", err)
		}
		out = Exported{Name: name + ".docx", ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Bytes: w.Bytes, Warnings: w.Warnings}
	case FormatEPUB:
		doc, err := prosemirror.Parse(raw)
		if err != nil {
			return Exported{}, fmt.Errorf("the page's document cannot be read")
		}
		book := epub.Book{Title: title, Author: d.userName(args, args.Principal.UserID), ID: "axiom-page-" + pageID,
			Chapters: []epub.Chapter{{Title: title, Doc: doc}}, Modified: time.Now()}
		var warnings []string
		if subpages {
			chapters, w := d.subpageChapters(args, page)
			book.Chapters = append(book.Chapters, chapters...)
			warnings = w
		}
		w, err := epub.Write(book)
		if err != nil {
			return Exported{}, fmt.Errorf("the page cannot be written as a book: %v", err)
		}
		out = Exported{Name: name + ".epub", ContentType: "application/epub+zip", Bytes: w.Bytes, Warnings: append(warnings, w.Warnings...)}
	case FormatHugo:
		doc, err := prosemirror.Parse(raw)
		if err != nil {
			return Exported{}, fmt.Errorf("the page's document cannot be read")
		}
		b := hugo.Write(doc, hugo.Meta{Title: title, Author: d.userName(args, args.Principal.UserID), Description: h.Description, Tags: h.Tags, Slug: h.Slug})
		z, err := b.Zip()
		if err != nil {
			return Exported{}, fmt.Errorf("the page cannot be written as a Hugo page bundle")
		}
		out = Exported{Name: b.Dir + ".zip", ContentType: "application/zip", Bytes: z, Warnings: b.Warnings, Bundle: &b}
	default:
		return Exported{}, fmt.Errorf("export as docx, markdown, epub or hugo, not %q", format)
	}
	if len(out.Bytes) > MaxExportBytes {
		return Exported{}, fmt.Errorf("the export is more than %d MB", MaxExportBytes>>20)
	}
	return out, nil
}

// subpageChapters are the page's subpages the caller may read, out of the
// trash, depth first in rank order, each a chapter.
func (d Deps) subpageChapters(args features.ServiceArgs, page map[string]any) ([]epub.Chapter, []string) {
	id := fmt.Sprint(page["_id"])
	value, _ := json.Marshal(id)
	svc := features.ServiceArgs{Ctx: args.Context(), Principal: features.ServicePrincipalFor(args.Principal.TenantID, "docs")}
	res, err := data.Find(svc, d.Records, data.Query{Entity: EntityPage, Filter: &data.Filter{Field: "ancestors", Op: "contains", Value: value}})
	if err != nil {
		return nil, []string{"the subpages could not be read"}
	}
	byParent := map[string][]map[string]any{}
	for _, r := range res.Records {
		p := map[string]any{}
		for k, v := range r {
			var x any
			_ = json.Unmarshal(v, &x)
			p[k] = x
		}
		if p["trashedAt"] != nil {
			continue
		}
		parent := fmt.Sprint(p["parent"])
		byParent[parent] = append(byParent[parent], p)
	}
	for _, kids := range byParent {
		sort.SliceStable(kids, func(i, j int) bool { return fmt.Sprint(kids[i]["rank"]) < fmt.Sprint(kids[j]["rank"]) })
	}
	var chapters []epub.Chapter
	var warnings []string
	var walk func(parent string)
	walk = func(parent string) {
		for _, p := range byParent[parent] {
			pid := fmt.Sprint(p["_id"])
			volume := fmt.Sprint(p["volume"])
			if !MayPage(args.Context(), args.Principal, volume, p, "read") {
				continue
			}
			dir, err := VolumeDir(d.Root, volume)
			if err != nil {
				continue
			}
			raw, err := os.ReadFile(dir + "/" + PagesFolder + "/" + pid + ".doc.json")
			if err != nil {
				warnings = append(warnings, "left out a subpage whose document cannot be read")
				continue
			}
			doc, err := prosemirror.Parse(raw)
			if err != nil {
				warnings = append(warnings, "left out a subpage whose document cannot be read")
				continue
			}
			t := strings.TrimSpace(fmt.Sprint(p["title"]))
			if t == "" || t == "<nil>" {
				t = "Untitled"
			}
			chapters = append(chapters, epub.Chapter{Title: t, Doc: doc})
			walk(pid)
		}
	}
	walk(id)
	return chapters, warnings
}

// wordComments are the page's open comment threads as Word comments, each
// anchored where its quote is found, replies after their thread.
func (d Deps) wordComments(args features.ServiceArgs, pageID string) []docx.Comment {
	if d.Records.Projections == nil {
		return nil
	}
	value, _ := json.Marshal(pageID)
	svc := features.ServiceArgs{Ctx: args.Context(), Principal: features.ServicePrincipalFor(args.Principal.TenantID, "docs")}
	res, err := data.Find(svc, d.Records, data.Query{Entity: EntityComment, Where: map[string]json.RawMessage{"page": value}, Sort: []data.Sort{{Field: "_createdAt"}}})
	if err != nil {
		return nil
	}
	type c struct {
		ID, Thread, Author, Body, Quote string
		Resolved                        bool
		At                              string
	}
	var all []c
	resolved := map[string]bool{}
	for _, r := range res.Records {
		var x c
		get := func(k string, into *string) { _ = json.Unmarshal(r[k], into) }
		get("_id", &x.ID)
		get("thread", &x.Thread)
		get("author", &x.Author)
		get("body", &x.Body)
		get("quote", &x.Quote)
		get("_createdAt", &x.At)
		_ = json.Unmarshal(r["resolved"], &x.Resolved)
		if x.Thread == "" && x.Resolved {
			resolved[x.ID] = true
		}
		all = append(all, x)
	}
	ids := map[uint64]bool{}
	for _, x := range all {
		if n, err := strconv.ParseUint(x.Author, 10, 64); err == nil {
			ids[n] = true
		}
	}
	names := d.userNames(args, ids)
	var out []docx.Comment
	for _, x := range all {
		if resolved[x.ID] || resolved[x.Thread] {
			continue
		}
		author := names[x.Author]
		if author == "" {
			author = "Someone"
		}
		out = append(out, docx.Comment{ID: x.ID, Author: author, Date: x.At, Text: plainMarkdown(x.Body), Quote: x.Quote, Thread: x.Thread})
	}
	return out
}

func (d Deps) userName(args features.ServiceArgs, id uint64) string {
	return d.userNames(args, map[uint64]bool{id: true})[strconv.FormatUint(id, 10)]
}

func (d Deps) userNames(args features.ServiceArgs, ids map[uint64]bool) map[string]string {
	out := map[string]string{}
	if d.Records.Users == nil || len(ids) == 0 {
		return out
	}
	list := make([]uint64, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	for id, u := range d.Records.Users(args.Principal.TenantID, list) {
		name := u.DisplayName
		if name == "" {
			name = u.Username
		}
		out[strconv.FormatUint(id, 10)] = name
	}
	return out
}

var markdownMarks = regexp.MustCompile("[*_`~]+")

// plainMarkdown is a comment's Markdown as a Word comment's text.
func plainMarkdown(md string) string {
	return strings.TrimSpace(markdownMarks.ReplaceAllString(md, ""))
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N} ._-]+`)

// fileName is a title as a file's name, without its extension.
func fileName(title string) string {
	n := strings.TrimSpace(unsafeName.ReplaceAllString(title, ""))
	if r := []rune(n); len(r) > 80 {
		n = strings.TrimSpace(string(r[:80]))
	}
	if n == "" {
		n = "page"
	}
	return n
}
