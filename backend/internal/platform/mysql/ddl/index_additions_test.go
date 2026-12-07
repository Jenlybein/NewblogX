package ddl_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"myblogx/internal/platform/mysql/ddl"
)

// TestIndexAdditionsStaySyncedWithSchemaSQL 静态验证 migrate.go 的 indexAdditions 清单
// 与 schema.sql 逐字一致，且无重复登记或破坏性 DDL，不依赖 Docker 即可在单测阶段暴露漂移。
func TestIndexAdditionsStaySyncedWithSchemaSQL(t *testing.T) {
	t.Parallel()

	additions := ddl.IndexAdditions()
	if len(additions) == 0 {
		t.Fatal("expected non-empty IndexAdditions")
	}

	seen := make(map[string]bool, len(additions))
	for _, add := range additions {
		if strings.TrimSpace(add.Table) == "" || strings.TrimSpace(add.Index) == "" || strings.TrimSpace(add.Columns) == "" {
			t.Fatalf("incomplete IndexAddition: %+v", add)
		}
		key := add.Table + "." + add.Index
		if seen[key] {
			t.Fatalf("duplicate IndexAddition: %s", key)
		}
		seen[key] = true

		blockRe := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+` + "`" + regexp.QuoteMeta(add.Table) + "`" + `\s*\((.*?)\)\s*ENGINE=`)
		m := blockRe.FindStringSubmatch(ddl.DDL)
		if m == nil {
			t.Fatalf("schema.sql missing table %q referenced by IndexAddition %q", add.Table, add.Index)
		}
		wantLine := fmt.Sprintf("KEY `%s` (%s)", add.Index, add.Columns)
		if !strings.Contains(m[1], wantLine) {
			t.Errorf("schema.sql table %s missing exact index declaration %s", add.Table, wantLine)
		}
	}
}
