package canalbase

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-mysql-org/go-mysql/mysql"
)

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	file := filepath.ToSlash(filepath.Join(dir, "atomic.txt"))
	data := []byte("hello")

	if err := WriteFileAtomic(file, data, 0o644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read file failed: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("unexpected file contents: %q", string(got))
	}
}

func TestLoadMasterInfoSaveReloadCustomFilename(t *testing.T) {
	dir := t.TempDir()

	m, err := LoadMasterInfo(dir, "image_ref_master.yaml", nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo initial failed: %v", err)
	}
	if pos := m.Position(); pos.Name != "" || pos.Pos != 0 {
		t.Fatalf("fresh MasterInfo should be empty, got %+v", pos)
	}

	m.lastSaveTime = time.Now().Add(-2 * time.Second)
	want := mysql.Position{Name: "mysql-bin.000001", Pos: 123}
	if err := m.Save(want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	masterFile := filepath.Join(dir, "image_ref_master.yaml")
	b, err := os.ReadFile(masterFile)
	if err != nil {
		t.Fatalf("read %s failed: %v", masterFile, err)
	}
	content := string(b)
	if !strings.Contains(content, "mysql-bin.000001") || !strings.Contains(content, "123") {
		t.Fatalf("unexpected master file contents: %s", content)
	}

	reloaded, err := LoadMasterInfo(dir, "image_ref_master.yaml", nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo reload failed: %v", err)
	}
	if got := reloaded.Position(); got != want {
		t.Fatalf("reloaded position mismatch: got=%+v want=%+v", got, want)
	}
}

func TestMasterInfoThrottleSaveForceAndClose(t *testing.T) {
	dir := t.TempDir()
	m, err := LoadMasterInfo(dir, "master.yaml", nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo failed: %v", err)
	}

	// Within 1s throttle window, Save updates in-memory position without writing to disk.
	m.lastSaveTime = time.Now()
	pos := mysql.Position{Name: "mysql-bin.000002", Pos: 456}
	if err := m.Save(pos); err != nil {
		t.Fatalf("throttled Save failed: %v", err)
	}
	if got := m.Position(); got != pos {
		t.Fatalf("in-memory position should update under throttle: got=%+v want=%+v", got, pos)
	}
	if _, err := os.Stat(filepath.Join(dir, "master.yaml")); !os.IsNotExist(err) {
		t.Fatalf("throttled Save should not write file yet, stat err=%v", err)
	}

	// Close must force-flush non-empty position to disk.
	if err := m.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	reloaded, err := LoadMasterInfo(dir, "master.yaml", nil)
	if err != nil {
		t.Fatalf("reload after Close failed: %v", err)
	}
	if got := reloaded.Position(); got != pos {
		t.Fatalf("position after Close mismatch: got=%+v want=%+v", got, pos)
	}

	// SaveForce bypasses throttle immediately.
	pos2 := mysql.Position{Name: "mysql-bin.000003", Pos: 789}
	if err := m.SaveForce(pos2); err != nil {
		t.Fatalf("SaveForce failed: %v", err)
	}
	reloaded2, err := LoadMasterInfo(dir, "master.yaml", nil)
	if err != nil {
		t.Fatalf("reload after SaveForce failed: %v", err)
	}
	if got := reloaded2.Position(); got != pos2 {
		t.Fatalf("position after SaveForce mismatch: got=%+v want=%+v", got, pos2)
	}
}

func TestLoadMasterInfoInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "master.yaml")
	if err := os.WriteFile(fp, []byte(":\n:\n"), 0o644); err != nil {
		t.Fatalf("write invalid yaml: %v", err)
	}
	if _, err := LoadMasterInfo(dir, "master.yaml", nil); err == nil {
		t.Fatal("invalid master.yaml should return error")
	}
}

func TestLoadMasterInfoEmptyDirAndNilSafety(t *testing.T) {
	m, err := LoadMasterInfo("", "master.yaml", nil)
	if err != nil {
		t.Fatalf("empty dataDir should not fail: %v", err)
	}
	if m == nil {
		t.Fatal("empty dataDir should return non-nil MasterInfo")
	}
	pos := mysql.Position{Name: "mysql-bin.000004", Pos: 100}
	if err := m.SaveForce(pos); err != nil {
		t.Fatalf("in-memory SaveForce failed: %v", err)
	}
	if got := m.Position(); got != pos {
		t.Fatalf("in-memory Position mismatch: got=%+v want=%+v", got, pos)
	}

	var nilMaster *MasterInfo
	if got := nilMaster.Position(); got != (mysql.Position{}) {
		t.Fatalf("nil MasterInfo Position should be zero, got %+v", got)
	}
	if err := nilMaster.SaveForce(pos); err != nil {
		t.Fatalf("nil MasterInfo SaveForce should be nil, got %v", err)
	}
	if err := nilMaster.Close(); err != nil {
		t.Fatalf("nil MasterInfo Close should be nil, got %v", err)
	}
}
