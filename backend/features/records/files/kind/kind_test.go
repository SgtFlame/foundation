package kind

import "testing"

func TestOf(t *testing.T) {
	for _, c := range []struct{ name, head, want string }{
		{"a.png", "\x89PNG\r\n\x1a\n0000", "image/png"},
		{"shot.png", "<!DOCTYPE html><script>alert(1)</script>", "text/html"},
		{"a.mov", "\x00\x00\x00\x14ftypqt  \x00\x00", "video/quicktime"},
		{"a.mp4", "\x00\x00\x00\x1cftypiso5\x00\x00", "video/mp4"},
		{"a.heic", "\x00\x00\x00\x1cftypheic\x00\x00", "image/heic"},
		{"a.docx", "PK\x03\x04aaaaaaaaaa", ByExtension[".docx"]},
		{"a.zip", "PK\x03\x04aaaaaaaaaa", "application/zip"},
		{"a.docx", "only some text", "text/plain"},
		{"a.csv", "a,b\n1,2\n3,4\n", "text/csv"},
		{"app.log", "12:00 it broke", "text/plain"},
	} {
		if got := Of(c.name, []byte(c.head)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if !Markup("x.txt", []byte(`<svg onload="alert(1)">`)) || !Markup("x.SVG", nil) || Markup("app.log", []byte("fine")) {
		t.Error("markup")
	}
}
