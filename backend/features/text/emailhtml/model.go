// Package emailhtml turns an email design, a list of blocks with a theme,
// into the HTML mail clients draw (tables and inline CSS, which Outlook's
// Word engine and Gmail's style stripping both keep), a hidden preheader
// and a plain-text twin (forge 62d-1). It is pure: a send renders without
// a UI session, and the designer and a model edit the same JSON.
//
// Merge fields ({{field}}) are kept as they are, for the send's merge to
// fill and escape; everything else a block holds is escaped here. A link
// or image address must be http(s), mailto (links) or a lone merge field;
// any other is dropped with a problem.
package emailhtml

// Block types.
const (
	Header  = "header"
	Text    = "text"
	Image   = "image"
	Button  = "button"
	Columns = "columns"
	Divider = "divider"
	Spacer  = "spacer"
	Offer   = "offer"
	Footer  = "footer"
)

// Types are the block types in the order a designer offers them.
var Types = []string{Header, Text, Image, Button, Columns, Divider, Spacer, Offer, Footer}

// InColumn are the block types a column may hold.
var InColumn = map[string]bool{Text: true, Image: true, Button: true, Divider: true, Spacer: true}

// Limits.
const (
	MaxBlocks  = 100
	MaxColumns = 3
	MaxText    = 20000
)

// Design is what a campaign holds: its blocks, theme and preheader.
type Design struct {
	Blocks    []Block `json:"blocks"`
	Theme     Theme   `json:"theme"`
	Preheader string  `json:"preheader"`
	Title     string  `json:"title"`
}

// Block is one block of an email. Which fields count depends on Type:
//
//   - header: Logo (image address), Title, Text (a line under it)
//   - text: Text, a small Markdown (paragraphs, # and ## headings, - lists,
//     **bold**, *italic*, [label](address))
//   - image: Src, Alt, Href, Width (pixels, at most the email's)
//   - button: Label, Href
//   - columns: Columns, two or three, each a list of text, image, button,
//     divider or spacer blocks
//   - divider: nothing
//   - spacer: Height (pixels, 24 when 0)
//   - offer: Src (an image), Title, Text, Code (a coupon), Label, Href
//   - footer: Text; the postal address and the unsubscribe link are always
//     added as the merge fields {{postalAddress}} and {{preferences}}
//
// Align (left, center, right) applies to header, text, image, button and
// footer; ID is the designer's and is not drawn.
type Block struct {
	ID      string   `json:"id,omitempty"`
	Type    string   `json:"type"`
	Title   string   `json:"title,omitempty"`
	Text    string   `json:"text,omitempty"`
	Logo    string   `json:"logo,omitempty"`
	Src     string   `json:"src,omitempty"`
	Alt     string   `json:"alt,omitempty"`
	Href    string   `json:"href,omitempty"`
	Label   string   `json:"label,omitempty"`
	Code    string   `json:"code,omitempty"`
	Width   int      `json:"width,omitempty"`
	Height  int      `json:"height,omitempty"`
	Align   string   `json:"align,omitempty"`
	Columns []Column `json:"columns,omitempty"`
}

// Column is one column of a columns block.
type Column struct {
	Blocks []Block `json:"blocks"`
}

// Theme holds an email's colours, font and width. Colours are #rgb or
// #rrggbb; anything else falls back to the default.
type Theme struct {
	Background string `json:"background,omitempty"` // around the email
	Body       string `json:"body,omitempty"`       // the email's own background
	Text       string `json:"text,omitempty"`
	Muted      string `json:"muted,omitempty"` // footer and captions
	Accent     string `json:"accent,omitempty"` // links and buttons
	Line       string `json:"line,omitempty"`   // dividers and card borders
	ButtonText string `json:"buttonText,omitempty"`
	Font       string `json:"font,omitempty"` // a CSS font stack
	Width      int    `json:"width,omitempty"`  // pixels, 480 to 800
	Radius     int    `json:"radius,omitempty"` // button and card corners
}

// DefaultTheme is what a theme's unset or invalid fields become.
var DefaultTheme = Theme{
	Background: "#f4f4f5", Body: "#ffffff", Text: "#1f2937", Muted: "#6b7280",
	Accent: "#2563eb", Line: "#e5e7eb", ButtonText: "#ffffff", Font: "Helvetica, Arial, sans-serif",
	Width: 600, Radius: 6,
}

// Problem is something Render left out or changed, at a path like
// blocks[2].href.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Result is a rendered email.
type Result struct {
	HTML     string    `json:"html"`
	Text     string    `json:"text"`
	Links    int       `json:"links"`
	Problems []Problem `json:"problems"`
}

// Merge fields every rendered email uses; the send fills them.
const (
	FieldPreferences = "preferences"
	FieldPostal      = "postalAddress"
)
