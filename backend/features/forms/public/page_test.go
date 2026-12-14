package public

import "testing"

func TestPageOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://ledgerly.example/p/1/spring": "https://ledgerly.example/p/1/spring",
		"https://ledgerly.example/a?b=c#d":    "https://ledgerly.example/a",
		"javascript:alert(1)":                 "",
		"https://u:p@ledgerly.example/":       "",
		"/relative":                           "",
		"":                                    "",
	} {
		if got := pageOf(in); got != want {
			t.Errorf("pageOf(%q) = %q, want %q", in, got, want)
		}
	}
}
