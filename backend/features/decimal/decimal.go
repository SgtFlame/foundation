// Package decimal is exact decimal arithmetic for money and quantities:
// values are exact rationals (math/big), written as decimal strings, and
// rounded only where a caller names a scale and a rounding mode. No float
// ever holds a value, so 0.1 + 0.2 is 0.3 and a ledger's lines sum to zero.
package decimal

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Mode is how a value is rounded to a scale.
type Mode string

const (
	HalfUp   Mode = "halfUp"   // ties away from zero (the default)
	HalfEven Mode = "halfEven" // ties to the even digit (banker's)
	Down     Mode = "down"     // toward zero
	Up       Mode = "up"       // away from zero
	Floor    Mode = "floor"    // toward negative infinity
	Ceiling  Mode = "ceiling"  // toward positive infinity
)

// Modes lists the rounding modes, for schemas.
var Modes = []string{string(HalfUp), string(HalfEven), string(Down), string(Up), string(Floor), string(Ceiling)}

// Parse reads a decimal from a string ("12.50", "-3", "1e3"), an integer,
// a JSON number or a money object {amount, currency}. A float64 is read by
// its shortest decimal form (strconv 'g' -1), so 0.1 is exactly 1/10.
func Parse(v any) (*big.Rat, error) {
	switch t := v.(type) {
	case nil:
		return new(big.Rat), nil
	case *big.Rat:
		return new(big.Rat).Set(t), nil
	case string:
		s := strings.TrimSpace(strings.ReplaceAll(t, ",", ""))
		if s == "" {
			return new(big.Rat), nil
		}
		r, ok := new(big.Rat).SetString(s)
		if !ok || strings.ContainsAny(s, "/") {
			return nil, fmt.Errorf("%q is not a decimal", t)
		}
		return r, nil
	case json.Number:
		return Parse(string(t))
	case int:
		return new(big.Rat).SetInt64(int64(t)), nil
	case int64:
		return new(big.Rat).SetInt64(t), nil
	case int32:
		return new(big.Rat).SetInt64(int64(t)), nil
	case uint64:
		return new(big.Rat).SetInt(new(big.Int).SetUint64(t)), nil
	case float64:
		return Parse(strconv.FormatFloat(t, 'g', -1, 64))
	case float32:
		return Parse(strconv.FormatFloat(float64(t), 'g', -1, 32))
	case map[string]any:
		if a, ok := t["amount"]; ok {
			return Parse(a)
		}
	}
	return nil, fmt.Errorf("%v is not a decimal", v)
}

// Round rounds r to scale digits after the point.
func Round(r *big.Rat, scale int, mode Mode) *big.Rat {
	if scale < 0 {
		scale = 0
	}
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(pow))
	num, den := scaled.Num(), scaled.Denom()
	q, m := new(big.Int).QuoRem(num, den, new(big.Int)) // truncated toward zero
	if m.Sign() != 0 {
		neg := num.Sign() < 0
		twice := new(big.Int).Mul(new(big.Int).Abs(m), big.NewInt(2))
		half := twice.Cmp(den) // <0 below half, 0 a tie, >0 above
		away := false
		switch mode {
		case Down:
		case Up:
			away = true
		case Floor:
			away = neg
		case Ceiling:
			away = !neg
		case HalfEven:
			away = half > 0 || (half == 0 && q.Bit(0) == 1)
		default: // HalfUp
			away = half >= 0
		}
		if away {
			if neg {
				q.Sub(q, big.NewInt(1))
			} else {
				q.Add(q, big.NewInt(1))
			}
		}
	}
	return new(big.Rat).SetFrac(q, pow)
}

// String writes r with exactly scale digits after the point, rounding
// half up when it has more.
func String(r *big.Rat, scale int) string {
	if scale < 0 {
		scale = 0
	}
	return Round(r, scale, HalfUp).FloatString(scale)
}

// Text writes r with as many digits as it needs (at least min, at most 18
// after the point, rounded half up beyond that): 1/4 is "0.25", 3 is "3".
func Text(r *big.Rat, min int) string {
	for s := min; s <= 18; s++ {
		if new(big.Rat).Set(Round(r, s, HalfUp)).Cmp(r) == 0 {
			return r.FloatString(s)
		}
	}
	return String(r, 18)
}

// Scale is the number of digits after the point a decimal string carries.
func Scale(s string) int {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(strings.TrimSpace(s)) - i - 1
	}
	return 0
}
