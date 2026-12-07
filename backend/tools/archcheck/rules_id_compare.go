package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const ctypeImportPath = "myblogx/internal/kernel/ctype"

var versionSegmentRe = regexp.MustCompile(`^v\d+$`)

// ── R13：禁止对 ctype.ID 直接使用字典序比较（A3 / #566）─────────────
//
// 背景见 docs/architecture/overview.md §六 A3 与 internal/kernel/ctype/id.go：
//
//	ctype.ID 的底层类型是 string（为让 OpenAPI 契约与 JSON 传输保持一致，避免雪花 ID
//	在 JS Number 中丢精度）。Go 允许对 string 底层类型直接使用 < / <= / > / >=，
//	但在十进制字符串语义下 "10" < "9" 成立，排序与水位比较会静默出错。
//	本规则借助 go/types 做精确类型解析（含 type Alias = ctype.ID、import 别名与跨包
//	字段/方法返回值），强制所有顺序比较显式走 .Uint64()。
//	等值比较（== / !=）不受限制。
func ruleIDNoLexCompare() Rule {
	return Rule{
		ID:    "R13",
		Slug:  "id-no-lex-compare",
		Title: "禁止对 ctype.ID 直接使用字典序比较（须显式调用 Uint64()）",
		Level: "error",
		Check: func(fset *token.FileSet, file *ast.File, rel string) []Violation {
			info := typeCheckSingleFile(fset, file)
			return checkIDNoLexCompare(fset, file, rel, info)
		},
		CheckTyped: checkIDNoLexCompare,
	}
}

func checkIDNoLexCompare(fset *token.FileSet, file *ast.File, rel string, info *types.Info) []Violation {
	if info == nil {
		return nil
	}
	var out []Violation
	ast.Inspect(file, func(n ast.Node) bool {
		be, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		switch be.Op {
		case token.LSS, token.LEQ, token.GTR, token.GEQ:
		default:
			return true
		}
		if isCtypeIDType(info.TypeOf(be.X)) || isCtypeIDType(info.TypeOf(be.Y)) {
			out = append(out, Violation{
				Rule: "R13",
				File: rel,
				Line: fset.Position(be.OpPos).Line,
				Msg:  fmt.Sprintf("禁止对 ctype.ID 直接使用 %s 字典序比较（\"10\" < \"9\"），请改用 .Uint64() 比较", be.Op),
			})
		}
		return true
	})
	return out
}

func isCtypeIDType(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	named, ok := t.(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	if obj == nil || obj.Pkg() == nil {
		return false
	}
	return obj.Pkg().Path() == ctypeImportPath && obj.Name() == "ID"
}

// moduleTypeChecker 在进程内仅解析本模块源码完成 go/types 类型推导：
//   - 不起外部 `go list` 子进程、不触发第三方依赖编译（无冷缓存开销）；
//   - 被导入的依赖包使用 IgnoreFuncBodies=true，只推导导出/包级类型与方法签名；
//   - 第三方与标准库包返回空 stub（它们不可能依赖本模块、也不可能返回 ctype.ID）。
type moduleTypeChecker struct {
	root       string
	modulePath string
	fset       *token.FileSet
	pkgs       map[string]*types.Package
	inProgress map[string]bool
	extStubs   map[string]*types.Package
	ctypeStub  *types.Package
}

func newModuleTypeChecker(root string, fset *token.FileSet) *moduleTypeChecker {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return &moduleTypeChecker{
		root:       absRoot,
		modulePath: readModulePath(absRoot),
		fset:       fset,
		pkgs:       make(map[string]*types.Package),
		inProgress: make(map[string]bool),
		extStubs:   make(map[string]*types.Package),
		ctypeStub:  newSyntheticCtypePackage(),
	}
}

func (tc *moduleTypeChecker) Import(path string) (*types.Package, error) {
	if pkg, ok := tc.pkgs[path]; ok {
		return pkg, nil
	}
	if tc.inProgress[path] {
		return tc.stubForExternal(path), nil
	}
	isCtype := path == ctypeImportPath || path == tc.modulePath+"/internal/kernel/ctype"
	if isCtype {
		dir := filepath.Join(tc.root, "internal", "kernel", "ctype")
		files := tc.parseProdDir(dir)
		if len(files) == 0 {
			tc.pkgs[path] = tc.ctypeStub
			return tc.ctypeStub, nil
		}
		tc.inProgress[path] = true
		defer delete(tc.inProgress, path)
		pkg := tc.checkDecls(ctypeImportPath, files)
		tc.pkgs[path] = pkg
		return pkg, nil
	}
	prefix := tc.modulePath + "/"
	if strings.HasPrefix(path, prefix) {
		relDir := strings.TrimPrefix(path, prefix)
		dir := filepath.Join(tc.root, filepath.FromSlash(relDir))
		files := tc.parseProdDir(dir)
		if len(files) == 0 {
			stub := tc.stubForExternal(path)
			tc.pkgs[path] = stub
			return stub, nil
		}
		tc.inProgress[path] = true
		defer delete(tc.inProgress, path)
		pkg := tc.checkDecls(path, files)
		tc.pkgs[path] = pkg
		return pkg, nil
	}
	return tc.stubForExternal(path), nil
}

func (tc *moduleTypeChecker) checkDecls(pkgPath string, files []*ast.File) *types.Package {
	cfg := types.Config{
		Importer:         tc,
		IgnoreFuncBodies: true,
		FakeImportC:      true,
		Error:            func(error) {},
	}
	pkg, _ := cfg.Check(pkgPath, tc.fset, files, nil)
	if pkg == nil {
		return tc.stubForExternal(pkgPath)
	}
	return pkg
}

func (tc *moduleTypeChecker) checkBodies(pkgPath string, files []*ast.File) *types.Info {
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
	}
	cfg := types.Config{
		Importer:    tc,
		FakeImportC: true,
		Error:       func(error) {},
	}
	_, _ = cfg.Check(pkgPath, tc.fset, files, info)
	return info
}

func (tc *moduleTypeChecker) packageImportPath(dir string) string {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	rel, err := filepath.Rel(tc.root, absDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return tc.modulePath
	}
	return tc.modulePath + "/" + filepath.ToSlash(rel)
}

func (tc *moduleTypeChecker) parseProdDir(dir string) []*ast.File {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []*ast.File
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		full := filepath.Join(dir, name)
		file, perr := parser.ParseFile(tc.fset, full, nil, parser.ParseComments)
		if perr != nil || hasBuildIgnore(file) {
			continue
		}
		files = append(files, file)
	}
	return files
}

func (tc *moduleTypeChecker) stubForExternal(path string) *types.Package {
	if pkg, ok := tc.extStubs[path]; ok {
		return pkg
	}
	pkg := types.NewPackage(path, guessPackageName(path))
	pkg.MarkComplete()
	tc.extStubs[path] = pkg
	return pkg
}

func typeCheckSingleFile(fset *token.FileSet, file *ast.File) *types.Info {
	imp := &singleFileImporter{
		ctypePkg: newSyntheticCtypePackage(),
		stubs:    make(map[string]*types.Package),
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
	}
	cfg := types.Config{
		Importer:    imp,
		FakeImportC: true,
		Error:       func(error) {},
	}
	_, _ = cfg.Check(file.Name.Name, fset, []*ast.File{file}, info)
	return info
}

type singleFileImporter struct {
	ctypePkg *types.Package
	stubs    map[string]*types.Package
}

func (s *singleFileImporter) Import(path string) (*types.Package, error) {
	if path == ctypeImportPath {
		return s.ctypePkg, nil
	}
	if pkg, ok := s.stubs[path]; ok {
		return pkg, nil
	}
	pkg := types.NewPackage(path, guessPackageName(path))
	pkg.MarkComplete()
	s.stubs[path] = pkg
	return pkg, nil
}

// newSyntheticCtypePackage 构造与 internal/kernel/ctype.ID 同签名的最小桩包，
// 供单文件规则自检与无完整 ctype 源码的临时目录测试使用。
func newSyntheticCtypePackage() *types.Package {
	pkg := types.NewPackage(ctypeImportPath, "ctype")
	idName := types.NewTypeName(token.NoPos, pkg, "ID", nil)
	idType := types.NewNamed(idName, types.Typ[types.String], nil)

	recv := types.NewVar(token.NoPos, pkg, "id", idType)
	uint64Res := types.NewTuple(types.NewVar(token.NoPos, pkg, "", types.Typ[types.Uint64]))
	strRes := types.NewTuple(types.NewVar(token.NoPos, pkg, "", types.Typ[types.String]))
	boolRes := types.NewTuple(types.NewVar(token.NoPos, pkg, "", types.Typ[types.Bool]))

	idType.AddMethod(types.NewFunc(token.NoPos, pkg, "Uint64", types.NewSignatureType(recv, nil, nil, nil, uint64Res, false)))
	idType.AddMethod(types.NewFunc(token.NoPos, pkg, "String", types.NewSignatureType(recv, nil, nil, nil, strRes, false)))
	idType.AddMethod(types.NewFunc(token.NoPos, pkg, "IsZero", types.NewSignatureType(recv, nil, nil, nil, boolRes, false)))
	pkg.Scope().Insert(idName)

	newIDParams := types.NewTuple(types.NewVar(token.NoPos, pkg, "v", types.Typ[types.Uint64]))
	idRes := types.NewTuple(types.NewVar(token.NoPos, pkg, "", idType))
	pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, "NewID", types.NewSignatureType(nil, nil, nil, newIDParams, idRes, false)))

	parseParams := types.NewTuple(types.NewVar(token.NoPos, pkg, "raw", types.Typ[types.String]))
	errType := types.Universe.Lookup("error").Type()
	parseRes := types.NewTuple(
		types.NewVar(token.NoPos, pkg, "", idType),
		types.NewVar(token.NoPos, pkg, "", errType),
	)
	pkg.Scope().Insert(types.NewFunc(token.NoPos, pkg, "ParseID", types.NewSignatureType(nil, nil, nil, parseParams, parseRes, false)))

	pkg.MarkComplete()
	return pkg
}

func readModulePath(root string) string {
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return "myblogx"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				return strings.Trim(fields[0], `"`)
			}
		}
	}
	return "myblogx"
}

func hasBuildIgnore(file *ast.File) bool {
	for _, cg := range file.Comments {
		if cg.Pos() > file.Package {
			break
		}
		for _, c := range cg.List {
			t := strings.TrimSpace(c.Text)
			if t == "//go:build ignore" || t == "// +build ignore" {
				return true
			}
		}
	}
	return false
}

func guessPackageName(importPath string) string {
	parts := strings.Split(importPath, "/")
	last := parts[len(parts)-1]
	if versionSegmentRe.MatchString(last) && len(parts) >= 2 {
		last = parts[len(parts)-2]
	}
	if idx := strings.LastIndex(last, ".v"); idx > 0 && versionSegmentRe.MatchString(last[idx+1:]) {
		last = last[:idx]
	}
	last = strings.TrimPrefix(last, "go-")
	last = strings.ReplaceAll(last, "-", "_")
	last = strings.ReplaceAll(last, ".", "_")
	if last == "" {
		return "pkg"
	}
	return last
}
