package schema_test

import "testing"

// TestRetiredFlatIncludeTablesHaveNoCodePath 守卫旧扁平收录中间表（#225）不再出现在建表脚本、testkit 与后端源码中。
func TestRetiredFlatIncludeTablesHaveNoCodePath(t *testing.T) {
	assertRetiredNamesAbsent(t, "旧扁平收录中间表已退役",
		[]string{"collection_article_models", "project_article_models"}, nil, true)
}
