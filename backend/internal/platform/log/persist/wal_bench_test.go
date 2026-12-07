package persist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type countingSink struct {
	batches int64
	lines   int64
}

func (s *countingSink) WriteBatch(_ context.Context, lines [][]byte) error {
	s.batches++
	s.lines += int64(len(lines))
	return nil
}

func (s *countingSink) Close() error { return nil }

func BenchmarkWALSinkAppendBatch500(b *testing.B) {
	dir := b.TempDir()
	sink, err := NewWALSink(nil, dir, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = sink.Close() }()

	batch := make([][]byte, 500)
	bigBody := strings.Repeat("x", 2048)
	for i := range batch {
		if i%10 == 0 {
			batch[i] = []byte(`{"event_id":` + itoa(i+1) + `,"request_body":"` + bigBody + `"}`)
		} else {
			batch[i] = []byte(`{"event_id":` + itoa(i+1) + `,"message":"audit_event","status_code":200}`)
		}
	}

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sink.WriteBatch(ctx, batch); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
		b.StartTimer()
	}
}

func BenchmarkReplayWAL_200SmallFiles(b *testing.B) {
	const fileCount = 200
	const linesPerFile = 5

	templatePayload := make([]string, fileCount)
	for f := 0; f < fileCount; f++ {
		var sb strings.Builder
		for j := 0; j < linesPerFile; j++ {
			id := f*linesPerFile + j + 1
			fmt.Fprintf(&sb, `{"event_id":%d,"ts":"2026-12-07 12:00:00.000","action_name":"update","success":1}`+"\n", id)
		}
		templatePayload[f] = sb.String()
	}

	ctx := context.Background()
	var totalBatches int64

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		walDir := b.TempDir()
		for f := 0; f < fileCount; f++ {
			name := fmt.Sprintf("%020d-%06d.jsonl", int64(f+1), f+1)
			if err := os.WriteFile(filepath.Join(walDir, name), []byte(templatePayload[f]), 0o644); err != nil {
				b.Fatal(err)
			}
		}
		sink := &countingSink{}
		b.StartTimer()

		replayed, err := ReplayWAL(ctx, walDir, sink)
		if err != nil {
			b.Fatal(err)
		}
		if replayed != fileCount || sink.lines != fileCount*linesPerFile {
			b.Fatalf("unexpected replay result: files=%d lines=%d", replayed, sink.lines)
		}
		totalBatches += sink.batches
	}
	b.ReportMetric(float64(totalBatches)/float64(b.N), "write_batches/op")
}
