package apperr_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"myblogx/internal/apperr"
)

// declaredCodes 枚举非测试源码里声明的全部 `Code = "..."` 常量。
//
// 从源码 AST 枚举而不是手抄一份清单：新增错误码时不会两边一起忘，
// 保证每条错误码常量都在唯一目录 catalog 里显式登记了 ProtocolKind 与文案。
func declaredCodes(t *testing.T) []apperr.Code {
	t.Helper()

	const dir, pkgName = ".", "apperr"
	pkgs, err := parser.ParseDir(token.NewFileSet(), dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", dir, err)
	}
	pkg, ok := pkgs[pkgName]
	if !ok {
		t.Fatalf("%s 里没有包 %s（枚举失败，别让这条守卫变成永真）", dir, pkgName)
	}

	var codes []apperr.Code
	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			gen, isGen := decl.(*ast.GenDecl)
			if !isGen || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value, isValue := spec.(*ast.ValueSpec)
				if !isValue || len(value.Values) != 1 {
					continue
				}
				ident, isIdent := value.Type.(*ast.Ident)
				if !isIdent || ident.Name != "Code" {
					continue
				}
				lit, isLit := value.Values[0].(*ast.BasicLit)
				if !isLit || lit.Kind != token.STRING {
					continue
				}
				raw, unquoteErr := strconv.Unquote(lit.Value)
				if unquoteErr != nil {
					t.Fatalf("错误码字面量无法解析: %v", unquoteErr)
				}
				codes = append(codes, apperr.Code(raw))
			}
		}
	}
	return codes
}

// TestCatalogInvariants 验证所有声明的 Code 常量都在唯一目录 catalog 中显式登记：
// 非空中文文案、合法的 ProtocolKind、无重复常量、无孤儿目录项。
func TestCatalogInvariants(t *testing.T) {
	t.Parallel()

	codes := declaredCodes(t)
	if len(codes) < 100 {
		t.Fatalf("只枚举到 %d 个错误码，枚举逻辑可能失效（别让这条守卫变成永真）", len(codes))
	}

	seen := make(map[apperr.Code]bool, len(codes))
	for _, code := range codes {
		if seen[code] {
			t.Errorf("错误码 %s 重复声明", code)
			continue
		}
		seen[code] = true

		kind, msg, ok := apperr.Lookup(code)
		if !ok {
			t.Errorf("%s 未在 catalog 中登记（请在对应 codes_*.go 的 registerAll 中补齐）", code)
			continue
		}
		if strings.TrimSpace(msg) == "" || msg == string(code) {
			t.Errorf("%s 缺少有效文案: %q", code, msg)
		}
		switch kind {
		case apperr.ProtocolValidation, apperr.ProtocolAuth, apperr.ProtocolService:
		default:
			t.Errorf("%s 的 ProtocolKind 非法: %d", code, kind)
		}
		if got := apperr.ProtocolOf(apperr.New(code)); got != kind {
			t.Errorf("%s ProtocolOf 返回 %d，与目录 %d 不一致", code, got, kind)
		}
		if got := apperr.Message(code); got != msg {
			t.Errorf("%s Message 返回 %q，与目录 %q 不一致", code, got, msg)
		}
	}

	if reg := apperr.RegisteredCount(); reg != len(seen) {
		t.Errorf("目录登记数 %d 与声明常量数 %d 不一致（存在孤儿目录项）", reg, len(seen))
	}
}

// TestPromotedValidationCodes 钉住显式升格为 ProtocolValidation 的错误码。
func TestPromotedValidationCodes(t *testing.T) {
	t.Parallel()

	for _, code := range []apperr.Code{
		apperr.CodeSiteAIDailyLimitInvalid,
		apperr.CodeImageAuditInvalid,
	} {
		if got := apperr.ProtocolOf(apperr.New(code)); got != apperr.ProtocolValidation {
			t.Errorf("%s 应为 ProtocolValidation，实际 %d", code, got)
		}
	}
}
