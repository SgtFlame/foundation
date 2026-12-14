package ads

import "testing"

func TestAmounts(t *testing.T) {
	for in, want := range map[string]string{"42.5": "42.50", "0.0": "0.00", "3": "3.00", "1.234": "1.234", "x": ""} {
		if got := Amount(in); got != want {
			t.Errorf("Amount(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"42500000": "42.50", "1234567": "1.234567", "0": "0.00", "1.5": ""} {
		if got := Micros(in); got != want {
			t.Errorf("Micros(%q) = %q, want %q", in, got, want)
		}
	}
	if Positive("0.00") || !Positive("0.01") {
		t.Error("Positive")
	}
	if Status("ENABLED") != "active" || Status("ARCHIVED") != "ended" || Status("DELETED") != "removed" || Status("odd") != "odd" {
		t.Error("Status")
	}
	if n := Int(2.6); n == nil || *n != 3 {
		t.Error("Int")
	}
}
