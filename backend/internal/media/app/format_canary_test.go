package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestMediaAppNoPercentDForIDFields is a gate canary for BUG-117:
// guards media/app against formatting string-backed ctype.ID values with %d
// (which prints %!d(ctype.ID=...) and is also checked by go vet printf).
func TestMediaAppNoPercentDForIDFields(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read media/app dir: %v", err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		checked++
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			format, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(format, "%d") {
				return true
			}
			for _, bad := range []string{"image=%d", "id=%d", "image_id=%d", "img=%d", "task=%d"} {
				if strings.Contains(strings.ToLower(format), bad) {
					for _, arg := range call.Args[1:] {
						if sel, ok := arg.(*ast.SelectorExpr); ok && (sel.Sel.Name == "ID" || strings.HasSuffix(sel.Sel.Name, "ID")) {
							t.Errorf("%s:%d uses %q with ID selector %s (use %%s for ctype.ID)",
								name, fset.Position(call.Pos()).Line, bad, sel.Sel.Name)
						}
					}
				}
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("expected at least one production Go file in internal/media/app")
	}
}
