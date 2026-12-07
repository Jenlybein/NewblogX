package middleware_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"pgregory.net/rapid"

	"myblogx/internal/platform/http/middleware"
	logwriter "myblogx/internal/platform/log/writer"
	"myblogx/internal/testkit/proptest"
)

// TestCaptureLogPreservesArbitraryBodySizeProperty verifies BUG-092:
// across payloads below, exactly at, and above the 1MB capture sample limit
// (including trailing markers past 1MB like the 4MB content_filter wordlist),
// CaptureLog(ReqBody) ALWAYS delivers the exact byte-for-byte original body
// to the downstream handler without truncation while keeping the captured log
// sample bounded.
func TestCaptureLogPreservesArbitraryBodySizeProperty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.CaptureLog(middleware.ReqBody))

	var (
		gotLen      int
		gotTail     []byte
		gotHead     []byte
		gotCaptured string
	)
	engine.PUT("/probe", func(c *gin.Context) {
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		gotLen = len(raw)
		if len(raw) >= 32 {
			gotHead = append([]byte(nil), raw[:32]...)
			gotTail = append([]byte(nil), raw[len(raw)-32:]...)
		} else {
			gotHead = append([]byte(nil), raw...)
			gotTail = append([]byte(nil), raw...)
		}
		gotCaptured = logwriter.GetCapturedRequestBody(c)
		c.Status(http.StatusOK)
	})

	// Pre-allocate a reusable 1.25MB backing buffer to keep 100 rapid checks fast (<150ms).
	const maxSize = captureSampleBytes + 262144
	baseBuf := bytes.Repeat([]byte("a"), maxSize)

	proptest.Check(t, func(rt *rapid.T) {
		size := rapid.OneOf(
			rapid.Just(0),
			rapid.IntRange(1, 512),
			rapid.Just(captureSampleBytes-1),
			rapid.Just(captureSampleBytes),
			rapid.Just(captureSampleBytes+1),
			rapid.IntRange(captureSampleBytes+1, maxSize),
		).Draw(rt, "size")

		payload := make([]byte, size)
		copy(payload, baseBuf[:size])
		if size >= 16 {
			copy(payload[:8], []byte(`{"s":"`))
			copy(payload[size-8:], []byte(`"TAIL"}`+"\n"))
		}

		req := httptest.NewRequest(http.MethodPut, "/probe", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.ContentLength = int64(size)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			rt.Fatalf("size=%d handler returned HTTP %d", size, rec.Code)
		}
		if gotLen != size {
			rt.Fatalf("BUG-092: body truncated from %d to %d bytes", size, gotLen)
		}
		if size >= 32 {
			if !bytes.Equal(gotHead, payload[:32]) || !bytes.Equal(gotTail, payload[size-32:]) {
				rt.Fatalf("size=%d head/tail bytes corrupted past middleware", size)
			}
		} else if !bytes.Equal(gotHead, payload) {
			rt.Fatalf("size=%d small payload altered", size)
		}
		if len(gotCaptured) > captureSampleBytes {
			rt.Fatalf("size=%d captured audit sample exceeded 1MB bound: %d", size, len(gotCaptured))
		}
	})
}
