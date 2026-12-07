package log_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/platform/log"
)

type testLineEncoder struct {
	payload string
	hint    int64
}

func (e testLineEncoder) AppendJSON(dst []byte) []byte {
	return append(dst, e.payload...)
}

func (e testLineEncoder) EstimateSize() int64 {
	if e.hint > 0 {
		return e.hint
	}
	return int64(len(e.payload)) + 64
}

type failingSink struct {
	err error
}

func (s failingSink) WriteBatch(context.Context, [][]byte) error { return s.err }
func (s failingSink) Close() error                               { return nil }

type panickingSink struct{}

func (panickingSink) WriteBatch(context.Context, [][]byte) error { panic("sink boom") }
func (panickingSink) Close() error                               { return nil }

func TestEmitEncodedFlushesAndDropsOversized(t *testing.T) {
	t.Parallel()

	sink := &memSink{}
	em := log.New(log.Options{
		Level:         log.LevelInfo,
		BufferEntries: 64,
		BatchSize:     8,
		FlushInterval: 10 * time.Millisecond,
	}, sink)

	// Below threshold level must be ignored.
	em.EmitEncoded(context.Background(), log.LevelDebug, testLineEncoder{payload: `{"k":"debug"}`})
	// Nil encoder must be ignored.
	em.EmitEncoded(context.Background(), log.LevelInfo, nil)
	// Oversized row must be dropped by flush without corrupting sibling rows.
	huge := `{"k":"` + strings.Repeat("z", log.MaxEventBytes) + `"}`
	em.EmitEncoded(context.Background(), log.LevelInfo, testLineEncoder{payload: huge, hint: 128})
	// Valid encoded rows across multiple batches.
	for i := 0; i < 12; i++ {
		em.EmitEncoded(context.Background(), log.LevelInfo, testLineEncoder{
			payload: `{"seq":` + string(rune('0'+(i%10))) + `,"ok":true}`,
		})
	}
	// Cancelled context must drop and count.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	em.EmitEncoded(canceledCtx, log.LevelInfo, testLineEncoder{payload: `{"k":"canceled"}`})

	ctx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer closeCancel()
	if err := em.Close(ctx); err != nil {
		t.Fatalf("close emitter: %v", err)
	}

	got := sink.Lines()
	if len(got) != 12 {
		t.Fatalf("expected 12 lines, got %d", len(got))
	}
	for i, line := range got {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			t.Fatalf("line %d invalid JSON: %v (%s)", i, err, string(line))
		}
		if obj["ok"] != true {
			t.Fatalf("line %d unexpected body: %s", i, string(line))
		}
	}
	st := em.Stats()
	if st.Oversized != 1 {
		t.Fatalf("expected Oversized=1, got %d", st.Oversized)
	}
	if st.Dropped != 1 {
		t.Fatalf("expected Dropped=1 (canceled), got %d", st.Dropped)
	}
	if st.Written != 12 {
		t.Fatalf("expected Written=12, got %d", st.Written)
	}
}

func TestEmitEncodedRespectsByteBudgetAndQueueFull(t *testing.T) {
	t.Parallel()

	em := log.New(log.Options{
		BufferEntries: 8,
		MaxBytes:      32,
		BatchSize:     8,
		FlushInterval: time.Hour,
	}, &memSink{})
	defer func() { _ = em.Close(context.Background()) }()

	em.EmitEncoded(context.Background(), log.LevelInfo, testLineEncoder{payload: `{"a":"1234567890"}`, hint: 128})
	st := em.Stats()
	if st.Dropped != 1 || st.Emitted != 0 || st.BufferedBytes != 0 {
		t.Fatalf("byte budget not enforced: %+v", st)
	}
}

func TestEncodeEscapingAndEnums(t *testing.T) {
	t.Parallel()

	// Verify all Level and Kind String() branches.
	wantLevels := map[log.Level]string{
		log.LevelDebug: "debug",
		log.LevelInfo:  "info",
		log.LevelWarn:  "warn",
		log.LevelError: "error",
		log.Level(99):  "unknown",
	}
	for lvl, want := range wantLevels {
		if got := lvl.String(); got != want {
			t.Fatalf("Level(%d).String() = %q, want %q", lvl, got, want)
		}
	}
	wantKinds := map[log.Kind]string{
		log.KindRuntime: "runtime",
		log.KindAccess:  "access",
		log.KindAudit:   "audit",
		log.KindLogin:   "login",
		log.KindCDC:     "cdc",
		log.KindReplay:  "replay",
		log.KindAICall:  "ai_call",
		log.Kind(99):    "unknown",
	}
	for kind, want := range wantKinds {
		if got := kind.String(); got != want {
			t.Fatalf("Kind(%d).String() = %q, want %q", kind, got, want)
		}
	}

	sink := &memSink{}
	em := log.New(log.Options{
		Service:       "svc",
		Env:           "test",
		Level:         log.LevelDebug,
		BufferEntries: 16,
		BatchSize:     32, // deliberately > BufferEntries to exercise clamp
		FlushInterval: time.Hour,
	}, sink)

	longStrs := make([]string, 40)
	for i := range longStrs {
		longStrs[i] = "x"
	}

	special := "quote\"slash\\nl\ncr\rtab\tctrl\x00\x0b\x1f中文"
	em.Emit(context.Background(), log.Event{
		Base: log.Base{
			Level: log.LevelWarn,
			Kind:  log.KindAICall,
		},
		Message: special,
		Fields: []log.Field{
			log.Str("escaped", special),
			log.Bool("flag_false", false),
			log.Strs("clipped", longStrs),
		},
	})

	// Also verify exported AppendJSONString matches JSON decoding.
	rawStr := log.AppendJSONString(nil, special)
	var decoded string
	if err := json.Unmarshal(rawStr, &decoded); err != nil || decoded != special {
		t.Fatalf("AppendJSONString roundtrip failed: raw=%s decoded=%q err=%v", rawStr, decoded, err)
	}

	if err := em.Close(context.Background()); err != nil {
		t.Fatalf("close emitter: %v", err)
	}
	lines := sink.Lines()
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	var obj map[string]any
	if err := json.Unmarshal(lines[0], &obj); err != nil {
		t.Fatalf("invalid escaped JSON: %v\n%s", err, string(lines[0]))
	}
	if obj["message"] != special || obj["escaped"] != special {
		t.Fatalf("escaped string mismatch: %+v", obj)
	}
	if obj["flag_false"] != false {
		t.Fatalf("expected flag_false=false, got %v", obj["flag_false"])
	}
	if arr, ok := obj["clipped"].([]any); !ok || len(arr) != 32 {
		t.Fatalf("expected clipped len=32, got %v", obj["clipped"])
	}
}

func TestEmitterLifecycleErrorsAndFileSinkEdges(t *testing.T) {
	t.Parallel()

	// Nil emitter safety.
	var nilEm *log.Emitter
	nilEm.Emit(context.Background(), log.Event{Message: "ignored"})
	nilEm.EmitLine(context.Background(), log.LevelInfo, []byte(`{"a":1}`))
	nilEm.EmitEncoded(context.Background(), log.LevelInfo, testLineEncoder{payload: `{"a":1}`})
	if st := nilEm.Stats(); st.Emitted != 0 {
		t.Fatalf("nil emitter stats should be zero: %+v", st)
	}
	if err := nilEm.Close(nil); err != nil {
		t.Fatalf("nil emitter close should succeed: %v", err)
	}

	// Nil sink + nil Close ctx + Emit/EmitLine after close + canceled ctx.
	emNilSink := log.New(log.Options{FlushInterval: 5 * time.Millisecond, BatchSize: 4}, nil)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	emNilSink.Emit(canceledCtx, log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "drop"})
	emNilSink.EmitLine(canceledCtx, log.LevelInfo, []byte(`{"drop":1}`))
	emNilSink.Emit(context.Background(), log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "ok"})
	if err := emNilSink.Close(nil); err != nil {
		t.Fatalf("nil sink close: %v", err)
	}
	emNilSink.Emit(context.Background(), log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "after-close"})
	emNilSink.EmitLine(context.Background(), log.LevelInfo, []byte(`{"after":1}`))
	if st := emNilSink.Stats(); st.Dropped != 2 || st.Written != 1 {
		t.Fatalf("unexpected nil sink stats: %+v", st)
	}

	// EmitLine byte budget & queue-full.
	emSmall := log.New(log.Options{BufferEntries: 4, MaxBytes: 10, BatchSize: 4, FlushInterval: time.Hour}, &memSink{})
	emSmall.EmitLine(context.Background(), log.LevelInfo, []byte(`{"too":"big"}`))
	if st := emSmall.Stats(); st.Dropped != 1 || st.BufferedBytes != 0 {
		t.Fatalf("EmitLine byte budget failed: %+v", st)
	}
	_ = emSmall.Close(context.Background())

	// Sink write error increments WriteErrors and does not count as Written.
	emErr := log.New(log.Options{BufferEntries: 16, BatchSize: 4, FlushInterval: 5 * time.Millisecond}, failingSink{err: errors.New("disk full")})
	emErr.Emit(context.Background(), log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "x"})
	_ = emErr.Close(context.Background())
	if st := emErr.Stats(); st.WriteErrors != 1 || st.Written != 0 {
		t.Fatalf("expected WriteErrors=1 Written=0, got %+v", st)
	}

	// Panicking sink is recovered by safego and increments WriteErrors.
	emPanic := log.New(log.Options{BufferEntries: 16, BatchSize: 1, FlushInterval: 5 * time.Millisecond}, panickingSink{})
	emPanic.Emit(context.Background(), log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "boom"})
	ctx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closeCancel()
	_ = emPanic.Close(ctx)
	if st := emPanic.Stats(); st.WriteErrors == 0 {
		t.Fatalf("expected WriteErrors>0 after sink panic, got %+v", st)
	}

	// Close respects timeout when sink blocks.
	bs := newBlockingSink()
	emBlock := log.New(log.Options{BufferEntries: 4, BatchSize: 1, FlushInterval: time.Hour}, bs)
	emBlock.Emit(context.Background(), log.Event{Base: log.Base{Level: log.LevelInfo}, Message: "block"})
	<-bs.started
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer shortCancel()
	if err := emBlock.Close(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on blocked close, got %v", err)
	}
	close(bs.release)
	_ = emBlock.Close(context.Background())

	// FileSink error & edge paths.
	if _, err := log.NewFileSink(filepath.Join(t.TempDir(), "missing", "dir", "app.log"), 0o644); err == nil {
		t.Fatal("expected error creating file sink in missing directory")
	}
	fs, err := log.NewFileSink(filepath.Join(t.TempDir(), "edge.log"), 0o644)
	if err != nil {
		t.Fatalf("new file sink: %v", err)
	}
	if err := fs.WriteBatch(context.Background(), nil); err != nil {
		t.Fatalf("empty WriteBatch should succeed: %v", err)
	}
	if err := fs.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := fs.Close(); err != nil {
		t.Fatalf("second close should be idempotent: %v", err)
	}
	if err := fs.WriteBatch(context.Background(), [][]byte{[]byte(`{"a":1}`)}); !errors.Is(err, log.ErrSinkClosed) {
		t.Fatalf("expected ErrSinkClosed after close, got %v", err)
	}

	// Oversized-only batch still counts as a batch and writes 0 lines.
	var writtenBatches atomic.Int64
	emOversizedOnly := log.New(log.Options{BufferEntries: 8, BatchSize: 4, FlushInterval: 5 * time.Millisecond}, &memSink{})
	emOversizedOnly.Emit(context.Background(), log.Event{
		Base:   log.Base{Level: log.LevelInfo},
		Fields: []log.Field{log.Str("big", strings.Repeat("a", log.MaxEventBytes))},
	})
	_ = emOversizedOnly.Close(context.Background())
	if st := emOversizedOnly.Stats(); st.Oversized != 1 || st.Batches == 0 || writtenBatches.Load() != 0 {
		t.Fatalf("unexpected oversized-only stats: %+v", st)
	}
}
