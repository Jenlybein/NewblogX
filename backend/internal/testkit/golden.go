package testkit

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// UpdateGoldenEnv 置为 "1" 时刷新 golden 文件。
const UpdateGoldenEnv = "UPDATE_GOLDEN"

// CompareGolden 比较 got 与 dir/name 的内容，update 为 true 时刷新基准文件。
func CompareGolden(t testing.TB, dir, name string, got []byte, update bool) {
	t.Helper()

	path := filepath.Join(dir, name)

	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("testkit: 创建 golden 目录失败: %v", err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("testkit: 写入 golden 失败: %v", err)
		}
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("testkit: 读取 golden %q 失败（首次生成请设 %s=1）: %v", path, UpdateGoldenEnv, err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("testkit: 与 golden %q 不一致\n--- want ---\n%s\n--- got ---\n%s\n（确认新行为正确后设 %s=1 刷新）",
			path, want, got, UpdateGoldenEnv)
	}
}
