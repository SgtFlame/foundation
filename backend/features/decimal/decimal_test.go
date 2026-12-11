package decimal

import (
	"math/big"
	"testing"

	"github.com/expr-lang/expr"
)

func TestRound(t *testing.T) {
	cases := []struct {
		in    string
		scale int
		mode  Mode
		want  string
	}{
		{"2.345", 2, HalfUp, "2.35"}, {"-2.345", 2, HalfUp, "-2.35"},
		{"2.345", 2, HalfEven, "2.34"}, {"2.355", 2, HalfEven, "2.36"},
		{"2.349", 2, Down, "2.34"}, {"-2.349", 2, Down, "-2.34"},
		{"2.341", 2, Up, "2.35"}, {"-2.341", 2, Floor, "-2.35"},
		{"-2.349", 2, Ceiling, "-2.34"}, {"2.5", 0, HalfUp, "3"},
		{"1620", 2, HalfUp, "1620.00"},
	}
	for _, c := range cases {
		r, _ := new(big.Rat).SetString(c.in)
		if got := Round(r, c.scale, c.mode).FloatString(c.scale); got != c.want {
			t.Errorf("Round(%s, %d, %s) = %s, want %s", c.in, c.scale, c.mode, got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[any]string{"0.1": "1/10", 0.1: "1/10", 3: "3", "1,620.00": "1620", "": "0"} {
		r, err := Parse(in)
		if err != nil || r.RatString() != want {
			t.Errorf("Parse(%v) = %v, %v; want %s", in, r, err, want)
		}
	}
	if _, err := Parse("abc"); err == nil {
		t.Error("abc parsed")
	}
	if _, err := Parse("1/3"); err == nil {
		t.Error("1/3 parsed as a decimal")
	}
}

func TestFunctions(t *testing.T) {
	cases := map[string]any{
		`decAdd(0.1, 0.2)`:                       "0.3",
		`decAdd("0.1", "0.2", "-0.3")`:           "0",
		`decMul(10, "150", 2)`:                   "1500.00",
		`decMul(decMul(10, 150), "0.08", 2)`:     "120.00",
		`decDiv(10, 3, 2)`:                       "3.33",
		`decDiv(2, 3, 2, "down")`:                "0.66",
		`decRound("2.345", 2, "halfEven")`:       "2.34",
		`decSum([{a: "1.10"}, {a: "2.20"}], "a")`: "3.3",
		`decCmp("1.0", 1)`:                       0,
		`dec("12.5", 2)`:                         "12.50",
		`decNeg("4.5")`:                          "-4.5",
		`decSub(1, "0.99")`:                      "0.01",
	}
	for src, want := range cases {
		opts := append([]expr.Option{}, Functions...)
		p, err := expr.Compile(src, opts...)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		got, err := expr.Run(p, nil)
		if err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", src, got, err, want)
		}
	}
}
