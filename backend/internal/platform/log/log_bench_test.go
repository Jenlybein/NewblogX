package log

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

type noopSink struct {
	lines int64
}

func (s *noopSink) WriteBatch(_ context.Context, lines [][]byte) error {
	s.lines += int64(len(lines))
	return nil
}

func (s *noopSink) Close() error { return nil }

func sampleBenchEvent() Event {
	return Event{
		Base: Base{
			TS:         time.Date(2026, 12, 7, 12, 34, 56, 789000000, time.UTC),
			Level:      LevelInfo,
			Kind:       KindRuntime,
			Service:    "blogx",
			Env:        "production",
			InstanceID: "host-1-42",
			RequestID:  "req-0123456789abcdef",
			TraceID:    "trace-0123456789abcdef",
			SpanID:     "span-12345678",
			EventName:  "http_request",
			UserID:     301900000000000001,
			IP:         "192.0.2.42",
		},
		Message: "GET /api/articles completed",
		Fields: []Field{
			Str("method", "GET"),
			Str("path", "/api/articles?page=1&limit=20"),
			Int("status_code", 200),
			Dur("latency_ms", 12*time.Millisecond),
			Bool("cached", true),
			Strs("tags", []string{"go", "perf", "cdc"}),
		},
	}
}

func BenchmarkEncodeEvent(b *testing.B) {
	ev := sampleBenchEvent()
	ev.EventID = 42
	buf := make([]byte, 0, 512)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf = encodeEvent(buf[:0], &ev, DefaultTimeFormat)
	}
	if len(buf) == 0 {
		b.Fatal("empty encoded event")
	}
}

func BenchmarkEmitterEmitHotPath(b *testing.B) {
	em := New(Options{
		Service:       "blogx",
		Env:           "production",
		InstanceID:    "host-1",
		Level:         LevelInfo,
		BufferEntries: 8192,
		MaxBytes:      DefaultMaxBytes,
		BatchSize:     DefaultBatchSize,
		FlushInterval: time.Millisecond,
	}, nil)
	defer func() {
		_ = em.Close(context.Background())
	}()

	ctx := context.Background()
	baseEv := sampleBenchEvent()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		em.Emit(ctx, baseEv)
	}
	b.StopTimer()
}

func BenchmarkEmitterFlush500(b *testing.B) {
	sink := &noopSink{}
	em := &Emitter{
		opts: Options{
			Service:       "blogx",
			Env:           "production",
			InstanceID:    "host-1",
			Level:         LevelInfo,
			BufferEntries: DefaultBufferEntries,
			MaxBytes:      DefaultMaxBytes,
			BatchSize:     DefaultBatchSize,
			FlushInterval: time.Hour,
			TimeFormat:    DefaultTimeFormat,
		},
		sink: sink,
	}

	batch := make([]record, DefaultBatchSize)
	baseEv := sampleBenchEvent()
	for i := range batch {
		ev := baseEv
		ev.EventID = uint64(i + 1)
		batch[i] = record{ev: ev, size: ev.size()}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		em.flush(batch)
	}
	if sink.lines == 0 {
		b.Fatal("no lines flushed")
	}
}

func BenchmarkWriterSinkWriteBatch500(b *testing.B) {
	sink := &WriterSink{w: io.Discard}
	lines := make([][]byte, 500)
	largePayload := strings.Repeat("a", 4096)
	for i := range lines {
		if i%10 == 0 {
			lines[i] = []byte(`{"event_id":1,"action_name":"audit","body":"` + largePayload + `"}`)
		} else {
			lines[i] = []byte(`{"event_id":2,"action_name":"article_update","target_id":"301900000000000001","success":1}`)
		}
	}

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sink.WriteBatch(ctx, lines); err != nil {
			b.Fatal(err)
		}
	}
}
