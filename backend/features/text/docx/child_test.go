package docx

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if ChildRequested() {
		ServeChild()
	}
	os.Exit(m.Run())
}

// The child reads a corpus file as Read does, and a hostile file fails in
// the child, not here.
func TestChildReader(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	read := ChildReader(exe)
	raw := corpus(t)["pythondocx.docx"]
	got, err := read(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := Read(raw)
	if string(got.File) != string(want.File) || len(got.Comments) != 1 || got.Title != "Quarterly plan" {
		t.Fatalf("the child read %s", got.File)
	}
	if _, err := read(context.Background(), []byte("PK\x03\x04 broken")); err == nil || !strings.Contains(err.Error(), "not a Word document") {
		t.Fatalf("a broken file: %v", err)
	}
}
