package persist

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failOnNthSink struct {
	failAt  int
	calls   int
	batches [][][]byte
}

func (s *failOnNthSink) WriteBatch(_ context.Context, lines [][]byte) error {
	s.calls++
	if s.calls == s.failAt {
		return errors.New("simulated clickhouse outage")
	}
	cp := make([][]byte, len(lines))
	for i, l := range lines {
		cp[i] = append([]byte(nil), l...)
	}
	s.batches = append(s.batches, cp)
	return nil
}

func (s *failOnNthSink) Close() error { return nil }

func TestReplayWALCoalescesSmallFilesIntoBoundedBatches(t *testing.T) {
	walDir := t.TempDir()
	const fileCount = 25
	const linesPerFile = 4

	var want []string
	for f := 0; f < fileCount; f++ {
		var sb strings.Builder
		for j := 0; j < linesPerFile; j++ {
			line := fmt.Sprintf(`{"event_id":%d,"seq":"f%02d-l%02d"}`, f*linesPerFile+j+1, f, j)
			want = append(want, line)
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
		name := fmt.Sprintf("%020d-%06d.jsonl", int64(f+1), f+1)
		if err := os.WriteFile(filepath.Join(walDir, name), []byte(sb.String()), 0o644); err != nil {
			t.Fatalf("write wal %s: %v", name, err)
		}
	}

	sink := &fakeSink{}
	replayed, err := ReplayWAL(context.Background(), walDir, sink)
	if err != nil {
		t.Fatalf("ReplayWAL failed: %v", err)
	}
	if replayed != fileCount {
		t.Fatalf("expected replayed=%d files, got %d", fileCount, replayed)
	}
	if sink.batchCount() != 1 {
		t.Fatalf("expected 25 small WAL files coalesced into 1 WriteBatch, got %d", sink.batchCount())
	}

	got := sink.allLines()
	if len(got) != len(want) {
		t.Fatalf("expected %d lines, got %d", len(want), len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d mismatch: got=%s want=%s", i, got[i], want[i])
		}
	}
	pending, _ := PendingBatches(walDir)
	if pending != 0 {
		t.Fatalf("expected 0 pending WAL files, got %d", pending)
	}
}

func TestReplayWALPreservesRemainingFilesOnMidGroupFailure(t *testing.T) {
	walDir := t.TempDir()
	const fileCount = 6
	const linesPerFile = 1000

	for f := 0; f < fileCount; f++ {
		var sb strings.Builder
		for j := 0; j < linesPerFile; j++ {
			fmt.Fprintf(&sb, `{"event_id":%d,"file":%d}`+"\n", f*linesPerFile+j+1, f)
		}
		name := fmt.Sprintf("%020d-%06d.jsonl", int64(f+1), f+1)
		if err := os.WriteFile(filepath.Join(walDir, name), []byte(sb.String()), 0o644); err != nil {
			t.Fatalf("write wal %s: %v", name, err)
		}
	}

	// First coalesced chunk (files 0,1 = 2000 lines) succeeds; second chunk (files 2,3) fails.
	flaky := &failOnNthSink{failAt: 2}
	replayed, err := ReplayWAL(context.Background(), walDir, flaky)
	if err == nil {
		t.Fatal("expected error when second coalesced batch fails")
	}
	if replayed != 2 {
		t.Fatalf("expected 2 files replayed before failure, got %d", replayed)
	}
	pending, _ := PendingBatches(walDir)
	if pending != 4 {
		t.Fatalf("expected 4 remaining WAL files untouched on disk, got %d", pending)
	}

	// Subsequent replay with healthy sink recovers all remaining 4 files (4000 lines) cleanly.
	healthy := &fakeSink{}
	replayed2, err := ReplayWAL(context.Background(), walDir, healthy)
	if err != nil {
		t.Fatalf("recovery ReplayWAL failed: %v", err)
	}
	if replayed2 != 4 {
		t.Fatalf("expected 4 recovered files, got %d", replayed2)
	}
	if got := len(healthy.allLines()); got != 4000 {
		t.Fatalf("expected 4000 recovered lines, got %d", got)
	}
	if left, _ := PendingBatches(walDir); left != 0 {
		t.Fatalf("expected 0 pending files after recovery, got %d", left)
	}
}

func TestWALSinkRecreatesDeletedDir(t *testing.T) {
	walDir := filepath.Join(t.TempDir(), "wal")
	s, err := NewWALSink(&fakeSink{fail: true}, walDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	if err := s.WriteBatch(context.Background(), lines(1, 2)); err != nil {
		t.Fatalf("first WAL write: %v", err)
	}
	if err := os.RemoveAll(walDir); err != nil {
		t.Fatalf("remove walDir: %v", err)
	}
	if err := s.WriteBatch(context.Background(), lines(10, 3)); err != nil {
		t.Fatalf("second WAL write after dir removal should recreate dir: %v", err)
	}
	pending, err := PendingBatches(walDir)
	if err != nil || pending != 1 {
		t.Fatalf("expected 1 recreated WAL batch, got pending=%d err=%v", pending, err)
	}
}
