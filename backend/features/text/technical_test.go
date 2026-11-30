package text

import (
	"strings"
	"testing"
)

func kinds(f []Finding) string {
	var k []string
	for _, x := range f {
		k = append(k, x.Kind)
	}
	return strings.Join(k, ",")
}

func TestTechnicalStyle(t *testing.T) {
	md := "# Install The Command Line Tool\n\nThe user should run the installer. We will show the result.\n\n1. Open a terminal.\n2. Run it. It prints a key. Copy the key somewhere safe.\n\n## Use the API with OAuth\n\n```\nwe will not be checked\n```\n"
	f := TechnicalStyle(md)
	if kinds(f) != "heading,person,person,tense,step" {
		t.Fatalf("findings %v", f)
	}
	if f[0].Message != `Write the heading in sentence case: "Install the command line tool"` || md[f[0].Start:f[0].End] != f[0].Quote {
		t.Fatalf("heading %+v", f[0])
	}
	for _, x := range f {
		if md[x.Start:x.End] != x.Quote {
			t.Fatalf("offsets of %+v", x)
		}
	}
}

func TestKindCheck(t *testing.T) {
	if f := KindCheck("# Rotate keys\n\nWhy.\n\n## Steps\n\n1. Open settings.\n", "howto"); len(f) != 0 {
		t.Fatalf("a good how-to: %v", f)
	}
	f := KindCheck("# Rotate keys\n\nSome text.\n", "howto")
	if kinds(f) != "section,section" || !strings.Contains(f[0].Message, "Steps section") {
		t.Fatalf("a how-to without steps: %v", f)
	}
	if f := KindCheck("# ADR 4\n\n## Status\n\n## Context\n\n## Decision\n", "adr"); len(f) != 1 || !strings.Contains(f[0].Message, "Consequences") {
		t.Fatalf("adr: %v", f)
	}
	if KindCheck("anything", "novel") != nil {
		t.Fatal("an unknown kind checked")
	}
}
