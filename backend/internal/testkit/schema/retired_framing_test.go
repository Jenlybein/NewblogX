package schema_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mysqlddl "myblogx/internal/platform/mysql/ddl"
	"myblogx/internal/testkit/schema"
)

// TestRetiredFramingTableHasNoCodePath 证明取景表与旧符号（#203/#205）在后端没有残留。
func TestRetiredFramingTableHasNoCodePath(t *testing.T) {
	assertRetiredNamesAbsent(t, "取景体系已下线",
		[]string{"picture_crop_models", "banner_crop_models"},
		[]string{
			"PictureCropRepository", "PictureCropRow",
			"CropTargetType", "CropTargetBanner", "CropTargetArticle", "CropTargetCollection",
			"deleteArticleCrop", "CropRepo", "cropRow",
		},
		false,
	)
}

func assertRetiredNamesAbsent(t *testing.T, label string, tables, symbols []string, checkModels bool) {
	t.Helper()
	for _, table := range tables {
		if strings.Contains(mysqlddl.DDL, "`"+table+"`") {
			t.Errorf("%s：schema.sql 仍在创建表 %q", label, table)
		}
	}
	if checkModels {
		retired := make(map[string]bool, len(tables))
		for _, table := range tables {
			retired[table] = true
		}
		for _, row := range schema.Models(schema.All) {
			namer, ok := row.(interface{ TableName() string })
			if !ok {
				t.Fatalf("schema.All 里的 %T 没有 TableName() 方法", row)
			}
			if retired[namer.TableName()] {
				t.Errorf("%s：testkit schema.All 仍登记表 %q", label, namer.TableName())
			}
		}
	}

	_, callerFile, _, ok := runtime.Caller(1)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	backendRoot := filepath.Join(filepath.Dir(callerFile), "..", "..", "..")
	names := append(append([]string(nil), tables...), symbols...)

	var hits []string
	err := filepath.WalkDir(backendRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || sameFile(path, callerFile) {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		text := string(data)
		for _, name := range names {
			if strings.Contains(text, name) {
				rel, _ := filepath.Rel(backendRoot, path)
				hits = append(hits, rel+" 命中 "+name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描后端源码失败: %v", err)
	}
	if len(hits) > 0 {
		t.Fatalf("%s，后端不得再引用：\n%s", label, strings.Join(hits, "\n"))
	}
}

func sameFile(a, b string) bool {
	absA, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	absB, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
}
