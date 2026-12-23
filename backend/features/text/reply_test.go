package text

import "testing"

// What a customer wrote, without the messages their program quoted.
func TestReply(t *testing.T) {
	for name, c := range map[string]struct{ in, written, quoted string }{
		"nothing quoted":     {"Hello,\r\nit fails.\r\n", "Hello,\nit fails.", ""},
		"gmail":              {"Thanks!\n\nOn Tue, 22 Dec 2026 at 10:00, Support <help@acme.test> wrote:\n\n> Try again\n> please", "Thanks!", "On Tue, 22 Dec 2026 at 10:00, Support <help@acme.test> wrote:\n\n> Try again\n> please"},
		"wrapped":            {"Thanks!\n\nOn Tue, 22 Dec 2026 at 10:00, Support\n<help@acme.test> wrote:\n> Try", "Thanks!", "On Tue, 22 Dec 2026 at 10:00, Support\n<help@acme.test> wrote:\n> Try"},
		"without marks":      {"Yes\n\nOn 22 Dec 2026, Support wrote:\nTry again", "Yes", "On 22 Dec 2026, Support wrote:\nTry again"},
		"another language":   {"Merci\n\nLe mar. 22 déc. 2026, Support a écrit :\n> Bonjour", "Merci", "Le mar. 22 déc. 2026, Support a écrit :\n> Bonjour"},
		"outlook":            {"Still broken\n\n________________________________\nFrom: Support <help@acme.test>\nSent: Tuesday\nTo: Dana\nSubject: RE: Login\n\nTry again", "Still broken", "________________________________\nFrom: Support <help@acme.test>\nSent: Tuesday\nTo: Dana\nSubject: RE: Login\n\nTry again"},
		"original message":   {"No\n-----Original Message-----\nFrom: x", "No", "-----Original Message-----\nFrom: x"},
		"answers between":    {"See below\n\nOn 22 Dec 2026, Support wrote:\n> Which browser?\nFirefox\n> Which version?\n140", "See below\n\nOn 22 Dec 2026, Support wrote:\n> Which browser?\nFirefox\n> Which version?\n140", ""},
		"only a quote":       {"> all of it", "> all of it", ""},
		"a sentence with On": {"On Monday it broke.\nWe wrote: nothing", "On Monday it broke.\nWe wrote: nothing", ""},
		"a colon before":     {"The error is:\n\nE42 from: x", "The error is:\n\nE42 from: x", ""},
		"signature after":    {"Fine\n\n> old\n--\nDana", "Fine", "> old\n--\nDana"},
	} {
		w, q := Reply(c.in)
		if w != c.written || q != c.quoted {
			t.Errorf("%s:\nwritten %q\nquoted  %q", name, w, q)
		}
	}
}

// Plain text stays as it was typed when it is drawn as Markdown.
func TestFromPlain(t *testing.T) {
	for in, want := range map[string]string{
		"one\ntwo\n\n\nthree":                "one  \ntwo\n\nthree",
		"# not a heading":                    `\# not a heading`,
		"#42 is mine":                        "#42 is mine",
		"- a\n1. b":                          "\\- a  \n1\\. b",
		"a * b * c [x](http://e.test) <img>": `a \* b \* c \[x\](http://e.test) \<img>`,
		"![p](https://t.test/a_b*c)":         `!\[p\](https://t.test/a_b*c)`,
		"my_file_name.txt and _this_":        `my_file_name.txt and \_this\_`,
		"see https://e.test/a_b?x=[1] _now_": `see https://e.test/a_b?x=[1] \_now\_`,
		"title\n===":                         "title  \n\\===",
		"> quoted":                           `\> quoted`,
		"  indented\n\tcode":                 "indented  \ncode",
	} {
		if got := FromPlain(in); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
}
