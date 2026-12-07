package writer

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	platformlog "myblogx/internal/platform/log"

	"github.com/sirupsen/logrus"
)

type discardSink struct{}

func (discardSink) WriteBatch(_ context.Context, _ [][]byte) error { return nil }
func (discardSink) Close() error                                   { return nil }

func installBenchPipeline(b *testing.B) Options {
	b.Helper()
	root := b.TempDir()
	deps := Options{
		LogConfig:    conf.Logrus{App: "blogx", Dir: root, WALDir: filepath.Join(root, "wal")},
		SystemConfig: conf.System{ServerID: 1, Env: "production"},
	}

	p := &pipeline{walDir: filepath.Join(root, "wal")}
	opts := platformlog.Options{
		Service:       "blogx",
		Env:           "production",
		InstanceID:    "1",
		Level:         platformlog.LevelInfo,
		BufferEntries: platformlog.DefaultBufferEntries,
		MaxBytes:      platformlog.DefaultMaxBytes,
		BatchSize:     platformlog.DefaultBatchSize,
		FlushInterval: time.Millisecond,
	}
	for _, rt := range routes {
		p.emitters[rt.kind] = platformlog.New(opts, discardSink{})
	}

	pipelineMu.Lock()
	old := activePipe
	activePipe = p
	pipelineMu.Unlock()

	b.Cleanup(func() {
		_ = p.close(context.Background())
		pipelineMu.Lock()
		activePipe = old
		pipelineMu.Unlock()
	})
	return deps
}

func BenchmarkEmitActionAudit_HotPath(b *testing.B) {
	deps := installBenchPipeline(b)
	input := ActionAuditInput{
		ActionName: "article_update",
		TargetType: "article",
		TargetID:   "301900000000000001",
		Method:     "PUT",
		Path:       "/api/articles/301900000000000001",
		StatusCode: 200,
		Success:    true,
		UserID:     ctype.NewID(301900000000000007),
		IP:         "192.0.2.10",
		RequestID:  "req-audit-bench-1",
		Extra:      map[string]string{"source": "editor", "mode": "publish"},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EmitActionAudit(deps, input)
	}
	b.StopTimer()
}

func BenchmarkEmitAICallLog_HotPath(b *testing.B) {
	deps := installBenchPipeline(b)
	input := AICallLogInput{
		Scene:            "scoring",
		Vendor:           "openai",
		Model:            "gpt-4o-mini",
		Stream:           false,
		Success:          true,
		Attempts:         1,
		UsageAvailable:   true,
		PromptTokens:     1200,
		CompletionTokens: 350,
		TotalTokens:      1550,
		CachedTokens:     400,
		LatencyMS:        640,
		UserID:           ctype.NewID(301900000000000007),
		RequestID:        "req-ai-bench-1",
		Extra:            map[string]string{"article_id": "301900000000000001"},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EmitAICallLog(deps, input)
	}
	b.StopTimer()
}

func BenchmarkEmitRuntimeLog_HotPath(b *testing.B) {
	deps := installBenchPipeline(b)
	logger := logrus.New()
	entry := &logrus.Entry{
		Logger:  logger,
		Time:    time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
		Level:   logrus.InfoLevel,
		Message: "GET /api/articles 200",
		Data: logrus.Fields{
			"event_id":    uint64(1001),
			"service":     "blogx",
			"env":         "production",
			"instance_id": "1",
			"request_id":  "req-rt-1",
			"trace_id":    "trace-rt-1",
			"event_name":  "http_request",
			"method":      "GET",
			"path":        "/api/articles",
			"status_code": 200,
			"latency_ms":  8,
			"ip":          "192.0.2.10",
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EmitRuntimeLog(deps.LogConfig.Dir, deps.LogConfig.App, entry)
	}
	b.StopTimer()
}
