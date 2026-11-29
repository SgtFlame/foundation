package docx

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// el is one element of a part, by local name (WordprocessingML's prefixes
// vary between writers, so names are matched without them).
type el struct {
	Name  string
	Space string
	Attr  map[string]string // by local name; a w: attribute wins over another of the same name
	Kids  []*el
	Text  string // the character data directly inside, for w:t, w:delText and w:instrText
}

// maxElements bounds the elements read from one part: a hostile file may
// repeat an element millions of times.
const maxElements = 2_000_000

var errTooComplex = errors.New("the document has too many elements to read")

// parse reads a part into its element tree.
func parse(r io.Reader, budget *int) (*el, error) {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	root := &el{Name: "#root"}
	stack := []*el{root}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			*budget--
			if *budget < 0 {
				return nil, errTooComplex
			}
			if len(stack) > 512 {
				return nil, errTooComplex
			}
			e := &el{Name: t.Name.Local, Space: t.Name.Space, Attr: map[string]string{}}
			for _, a := range t.Attr {
				if _, ok := e.Attr[a.Name.Local]; ok && !strings.HasSuffix(a.Name.Space, "/main") && a.Name.Space != "w" {
					continue
				}
				e.Attr[a.Name.Local] = a.Value
			}
			parent := stack[len(stack)-1]
			parent.Kids = append(parent.Kids, e)
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top := stack[len(stack)-1]
			if len(top.Text) < 1<<20 {
				top.Text += string(t)
			}
		}
	}
	return root, nil
}

// kid is the first child named name.
func (e *el) kid(name string) *el {
	if e == nil {
		return nil
	}
	for _, k := range e.Kids {
		if k.Name == name {
			return k
		}
	}
	return nil
}

// path follows children by name.
func (e *el) path(names ...string) *el {
	for _, n := range names {
		e = e.kid(n)
	}
	return e
}

// all is every descendant named name, in document order.
func (e *el) all(name string) []*el {
	var out []*el
	var walk func(*el)
	walk = func(x *el) {
		for _, k := range x.Kids {
			if k.Name == name {
				out = append(out, k)
			}
			walk(k)
		}
	}
	if e != nil {
		walk(e)
	}
	return out
}

// val is an attribute, "" when e is nil.
func (e *el) val(name string) string {
	if e == nil {
		return ""
	}
	return e.Attr[name]
}

// on tells whether a toggle property (w:b, w:i …) is set: present and not
// w:val="0"/"false"/"none".
func (e *el) on(name string) bool {
	k := e.kid(name)
	if k == nil {
		return false
	}
	switch strings.ToLower(k.val("val")) {
	case "0", "false", "off", "none":
		return false
	}
	return true
}
