// Package textexpr is the functions over text that expressions get, in
// prefabs' = expressions, graphs' Expression nodes and workflows' parameters
// (forge 68z-1).
package textexpr

import (
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/text"
	"github.com/expr-lang/expr"
)

// Functions:
//
//	plainMarkdown(markdown, max?)   the text without its Markdown on one line, for
//	                            a label, a title or an excerpt; cut after max
//	                            characters with an ellipsis. nil is empty
var Functions = []expr.Option{
	expr.Function("plainMarkdown", func(p ...any) (any, error) {
		md := ""
		switch v := p[0].(type) {
		case nil:
		case string:
			md = v
		default:
			return nil, fmt.Errorf("plainMarkdown takes a text, not %T", v)
		}
		max := 0
		if len(p) > 1 {
			switch n := p[1].(type) {
			case int:
				max = n
			case float64:
				max = int(n)
			default:
				return nil, fmt.Errorf("plainMarkdown's length is a number, not %T", n)
			}
		}
		return text.Plain(md, max), nil
	}, new(func(any) string), new(func(any, any) string)),
}
