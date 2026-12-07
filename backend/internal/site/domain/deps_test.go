package domain_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestSiteDomainDoesNotImportPlatform is a layer-direction canary for BUG-099:
// internal/site/domain must not depend on internal/platform, site/app, or site/adapter.
func TestSiteDomainDoesNotImportPlatform(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read site/domain directory: %v", err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		checked++
		for _, imp := range file.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", name, err)
			}
			for _, forbidden := range []string{
				"myblogx/internal/platform",
				"myblogx/internal/site/app",
				"myblogx/internal/site/adapter",
			} {
				if p == forbidden || strings.HasPrefix(p, forbidden+"/") {
					t.Fatalf("site/domain/%s illegally imports %q (violates BUG-099 unidirectional dependency)", name, p)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one production Go file in internal/site/domain")
	}
}
