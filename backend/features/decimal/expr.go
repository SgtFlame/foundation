package decimal

import (
	"fmt"
	"math/big"

	"github.com/expr-lang/expr"
)

// Functions are the exact-decimal functions expressions get (in graphs'
// Expression nodes, workflows' parameters and prefabs' = expressions).
// Each takes decimals as strings or numbers and returns a decimal string,
// so an amount is never a float:
//
//	dec(x, scale?)              x as a decimal string (rounded half up to scale when given)
//	decAdd(a, b, ...)           the exact sum
//	decSub(a, b)                a - b
//	decMul(a, b, scale?, mode?) a × b, rounded when a scale is given
//	decDiv(a, b, scale, mode?)  a ÷ b rounded to scale (half up unless mode)
//	decRound(a, scale, mode?)   a rounded
//	decSum(list, field?)        the sum of a list (of the field of each item)
//	decCmp(a, b)                -1, 0 or 1
//	decNeg(a), decAbs(a)        the negation, the absolute value
var Functions = []expr.Option{
	fn("dec", func(p ...any) (any, error) {
		r, err := arg(p, 0)
		if err != nil {
			return nil, err
		}
		if len(p) > 1 {
			s, err := intArg(p[1])
			if err != nil {
				return nil, err
			}
			return String(r, s), nil
		}
		return Text(r, 0), nil
	}),
	fn("decAdd", func(p ...any) (any, error) {
		sum := new(big.Rat)
		for i := range p {
			r, err := arg(p, i)
			if err != nil {
				return nil, err
			}
			sum.Add(sum, r)
		}
		return Text(sum, 0), nil
	}),
	fn("decSub", func(p ...any) (any, error) {
		a, b, err := two(p)
		if err != nil {
			return nil, err
		}
		return Text(new(big.Rat).Sub(a, b), 0), nil
	}),
	fn("decMul", func(p ...any) (any, error) {
		a, b, err := two(p)
		if err != nil {
			return nil, err
		}
		return rounded(new(big.Rat).Mul(a, b), p[2:])
	}),
	fn("decDiv", func(p ...any) (any, error) {
		a, b, err := two(p)
		if err != nil {
			return nil, err
		}
		if b.Sign() == 0 {
			return nil, fmt.Errorf("decDiv: division by zero")
		}
		if len(p) < 3 {
			return nil, fmt.Errorf("decDiv: give a scale, as decDiv(a, b, 2)")
		}
		return rounded(new(big.Rat).Quo(a, b), p[2:])
	}),
	fn("decRound", func(p ...any) (any, error) {
		r, err := arg(p, 0)
		if err != nil {
			return nil, err
		}
		if len(p) < 2 {
			return nil, fmt.Errorf("decRound: give a scale, as decRound(a, 2)")
		}
		return rounded(r, p[1:])
	}),
	fn("decSum", func(p ...any) (any, error) {
		if len(p) == 0 {
			return "0", nil
		}
		field := ""
		if len(p) > 1 {
			field, _ = p[1].(string)
		}
		sum := new(big.Rat)
		list, _ := p[0].([]any)
		for _, item := range list {
			v := item
			if field != "" {
				m, _ := item.(map[string]any)
				v = m[field]
			}
			r, err := Parse(v)
			if err != nil {
				return nil, err
			}
			sum.Add(sum, r)
		}
		return Text(sum, 0), nil
	}),
	fn("decCmp", func(p ...any) (any, error) {
		a, b, err := two(p)
		if err != nil {
			return nil, err
		}
		return a.Cmp(b), nil
	}),
	fn("decNeg", func(p ...any) (any, error) {
		r, err := arg(p, 0)
		if err != nil {
			return nil, err
		}
		return Text(r.Neg(r), 0), nil
	}),
	fn("decAbs", func(p ...any) (any, error) {
		r, err := arg(p, 0)
		if err != nil {
			return nil, err
		}
		return Text(r.Abs(r), 0), nil
	}),
}

// Names are the functions' names.
var Names = []string{"dec", "decAdd", "decSub", "decMul", "decDiv", "decRound", "decSum", "decCmp", "decNeg", "decAbs"}

func fn(name string, f func(p ...any) (any, error)) expr.Option {
	return expr.Function(name, f)
}

func arg(p []any, i int) (*big.Rat, error) {
	if i >= len(p) {
		return new(big.Rat), nil
	}
	return Parse(p[i])
}

func two(p []any) (*big.Rat, *big.Rat, error) {
	if len(p) < 2 {
		return nil, nil, fmt.Errorf("give two decimals")
	}
	a, err := Parse(p[0])
	if err != nil {
		return nil, nil, err
	}
	b, err := Parse(p[1])
	return a, b, err
}

func rounded(r *big.Rat, rest []any) (any, error) {
	if len(rest) == 0 {
		return Text(r, 0), nil
	}
	s, err := intArg(rest[0])
	if err != nil {
		return nil, err
	}
	mode := HalfUp
	if len(rest) > 1 {
		m, _ := rest[1].(string)
		mode = Mode(m)
		if !validMode(mode) {
			return nil, fmt.Errorf("unknown rounding mode %q (one of %v)", m, Modes)
		}
	}
	return Round(r, s, mode).FloatString(max(s, 0)), nil
}

func validMode(m Mode) bool {
	for _, s := range Modes {
		if string(m) == s {
			return true
		}
	}
	return m == ""
}

func intArg(v any) (int, error) {
	r, err := Parse(v)
	if err != nil || !r.IsInt() {
		return 0, fmt.Errorf("a scale must be a whole number, not %v", v)
	}
	return int(r.Num().Int64()), nil
}
