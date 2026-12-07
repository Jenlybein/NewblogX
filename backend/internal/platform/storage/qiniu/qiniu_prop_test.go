package qiniu

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/qiniu/go-sdk/v7/storage"
	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/testkit/proptest"
)

type qiniuRoundTripFunc func(*http.Request) (*http.Response, error)

func (f qiniuRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestIsNoSuchFileIdempotencyProperty verifies BUG-109:
// deleting already-cleaned Qiniu objects is idempotent: Qiniu error codes 612
// (no such file) and 631 (no such bucket) and "no such file" messages are
// recognized as no-such-file, while nil and unrelated status codes / messages
// are never silently swallowed.
func TestIsNoSuchFileIdempotencyProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		if isNoSuchFile(nil) {
			rt.Fatal("nil error must not match isNoSuchFile")
		}
		code := rapid.OneOf(
			rapid.Just(612),
			rapid.Just(631),
			rapid.Just(614),
			rapid.Just(401),
			rapid.Just(500),
			rapid.IntRange(200, 700),
		).Draw(rt, "code")
		errInfo := &storage.ErrorInfo{Code: code, Err: "status error"}
		want := code == 612 || code == 631
		if got := isNoSuchFile(errInfo); got != want {
			rt.Fatalf("isNoSuchFile(code=%d) = %v, want %v", code, got, want)
		}

		msg := rapid.SampledFrom([]string{
			"no such file or directory",
			"No Such File or Directory",
			"bad token",
			"access denied",
			"file exists",
			"rate limit exceeded",
		}).Draw(rt, "msg")
		wantMsg := strings.Contains(strings.ToLower(msg), "no such file")
		if got := isNoSuchFile(errors.New(msg)); got != wantMsg {
			rt.Fatalf("isNoSuchFile(%q) = %v, want %v", msg, got, wantMsg)
		}
	})
}

// TestCensorImageRequestURIAndScenesProperty verifies BUG-112 and BUG-113:
// across arbitrary bucket names and object keys, CensorImage always sends:
//   - Authorization header with "Qiniu " prefix (SignRequestV2, never QBox)
//   - data.uri in canonical "qiniu:///<bucket>/<key>" form (never "bucket:key")
//   - params.scenes equal to the exact 5 valid Qiniu censor codes
func TestCensorImageRequestURIAndScenesProperty(t *testing.T) {
	wantScenes := []string{"pulp", "terror", "politician", "ads", "behavior"}

	var (
		mu         sync.Mutex
		gotAuth    string
		gotBody    []byte
		suggestion string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotBody = body
		sug := suggestion
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"result":{"suggestion":"` + sug + `"}}`))
	}))
	defer srv.Close()

	proptest.Check(t, func(rt *rapid.T) {
		bucket := rapid.StringMatching(`[a-z][a-z0-9-]{1,16}`).Draw(rt, "bucket")
		seg1 := rapid.StringMatching(`[a-z0-9_-]{1,12}`).Draw(rt, "seg1")
		seg2 := rapid.StringMatching(`[a-z0-9._-]{1,16}`).Draw(rt, "seg2")
		key := seg1 + "/" + seg2
		curSug := rapid.SampledFrom([]string{"pass", "review", "block"}).Draw(rt, "suggestion")

		mu.Lock()
		suggestion = curSug
		gotAuth = ""
		gotBody = nil
		mu.Unlock()

		st := New(conf.QiNiu{
			Enable:    true,
			Bucket:    bucket,
			AccessKey: "ak-prop",
			SecretKey: "sk-prop",
		})
		st.censorEndpoint = srv.URL

		gotSug, err := st.CensorImage(context.Background(), bucket, key)
		if err != nil {
			rt.Fatalf("CensorImage(%q, %q) failed: %v", bucket, key, err)
		}
		if gotSug.Suggestion != curSug {
			rt.Fatalf("suggestion got=%q want=%q", gotSug.Suggestion, curSug)
		}
		mu.Lock()
		authHdr := gotAuth
		rawBody := append([]byte(nil), gotBody...)
		mu.Unlock()
		if !strings.HasPrefix(authHdr, "Qiniu ") {
			rt.Fatalf("Authorization must use Qiniu prefix, got %q", authHdr)
		}

		var payload struct {
			Data struct {
				URI string `json:"uri"`
			} `json:"data"`
			Params struct {
				Scenes []string `json:"scenes"`
			} `json:"params"`
		}
		if err := json.Unmarshal(rawBody, &payload); err != nil {
			rt.Fatalf("unmarshal censor body failed: %v (%s)", err, rawBody)
		}
		wantURI := "qiniu:///" + bucket + "/" + key
		if payload.Data.URI != wantURI {
			rt.Fatalf("data.uri = %q, want %q", payload.Data.URI, wantURI)
		}
		if !reflect.DeepEqual(payload.Params.Scenes, wantScenes) {
			rt.Fatalf("params.scenes = %v, want %v", payload.Params.Scenes, wantScenes)
		}
	})
}
