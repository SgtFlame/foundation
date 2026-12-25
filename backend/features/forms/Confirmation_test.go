package forms

import (
	"encoding/json"
	"testing"
)

func TestConfirmation(t *testing.T) {
	for in, want := range map[string]*Redirect{
		`{"message":"Thanks"}`: nil,
		`null`:                 nil,
		`{"redirect":"https://www.trafnoai.com/a?b=c"}`:                      {"https://www.trafnoai.com/a?b=c", "trafnoai.com", 5},
		`{"redirect":"https://trafnoai.com","site":"Trafno AI","seconds":0}`: {"https://trafnoai.com", "Trafno AI", 0},
		`{"redirect":"/p/1/thanks","seconds":600}`:                           {"/p/1/thanks", "the next page", 60},
		`{"redirect":"http://trafnoai.com"}`:                                 nil,
		`{"redirect":"javascript:alert(1)"}`:                                 nil,
		`{"redirect":"//evil.example"}`:                                      nil,
		`{"redirect":"/\\evil.example"}`:                                     nil,
		`{"redirect":"https://a:b@evil.example"}`:                            nil,
		`{"redirect":"www.trafnoai.com/hi"}`:                                 {"https://www.trafnoai.com/hi", "trafnoai.com", 5},
		`{"redirect":"thanks"}`:                                              nil,
		`{"redirect":"trafnoai.com:99999x"}`:                                 nil,
	} {
		got := ConfirmationOf(json.RawMessage(in)).Next()
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: %+v, want %+v", in, got, want)
		}
	}
	if c := ConfirmationOf(json.RawMessage(`{"message":"Thanks","seconds":"soon"}`)); c.Message != "Thanks" {
		t.Errorf("a wrong value cost the message: %+v", c)
	}
	if ps := CheckConfirmation(json.RawMessage(`{"redirect":"http://trafnoai.com","seconds":90}`)); len(ps) != 2 {
		t.Errorf("problems %+v", ps)
	}
	if ps := CheckConfirmation(json.RawMessage(`{"redirect":"https://trafnoai.com","seconds":3}`)); len(ps) != 0 {
		t.Errorf("problems %+v", ps)
	}
}

func TestSubmitText(t *testing.T) {
	for in, want := range map[string]string{`"  Join \n now "`: "Join now", `null`: "", `""`: "", `7`: ""} {
		if got := SubmitTextOf(json.RawMessage(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	if ps := CheckSubmitText(json.RawMessage(`"Rejoignez-nous dès aujourd’hui, à bientôt"`)); len(ps) != 1 || ps[0].Path != "submitText" {
		t.Errorf("41 characters: %+v", ps)
	}
	if ps := CheckSubmitText(json.RawMessage(`"éééééééééééééééééééééééééééééééééééééééé"`)); len(ps) != 0 {
		t.Errorf("40 characters: %+v", ps)
	}
}
