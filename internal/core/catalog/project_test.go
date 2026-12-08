package catalog

import (
	"strings"
	"testing"
)

// From cxp internal/core/engine/creation_notices_test.go:86.
func TestProjectLabel(t *testing.T) {
	catalog := testCatalog(t)
	for in, want := range map[string]string{
		"/home/baka":                    "baka",
		"/home/baka/a:b":                "a-b",
		`C:\work\proj\`:                 "proj",
		"/":                             "root",
		"":                              "helper default directory",
		"/x/" + strings.Repeat("长", 70): strings.Repeat("长", 61) + "...",
	} {
		if got := catalog.projectLabel(in); got != want {
			t.Errorf("projectLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
