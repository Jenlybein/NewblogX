package qiniu

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"myblogx/conf"
	"myblogx/internal/apperr"
)

// FuzzSniffImageAndImageInfo fuzzes BUG-114 (Qiniu ?imageInfo decoding + raw
// image header sniffing fallback):
//   - arbitrary binary payloads (including raw PNG starting with 0x89 returned
//     instead of JSON, truncated headers, corrupt BMP/JPEG/GIF, malformed JSON)
//     must never panic;
//   - the first request issued by ImageInfo must put "imageInfo" as the FIRST
//     query token (before signature parameters);
//   - when both channels fail, the error carries CodeStorageImageInfoInvalid
//     with the controlled Chinese user message (never raw Go JSON errors).
func FuzzSniffImageAndImageInfo(f *testing.F) {
	f.Add([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'})
	f.Add([]byte(`{"format":"png","width":64,"height":48,"size":1024}`))
	f.Add([]byte(`{"format":"webp","width":0,"height":0}`))
	f.Add([]byte("GIF89a\x04\x00\x03\x00\x00\x00\x00"))
	f.Add([]byte("BM6\x00\x00\x00\x00\x00\x00\x006\x00\x00\x00(\x00\x00\x00\x08\x00\x00\x00\x06\x00\x00\x00\x01\x00\x18\x00"))
	f.Add([]byte("not an image"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 16384 {
			raw = raw[:16384]
		}

		// 1. Direct header sniffer must never panic and valid results must have positive geometry & format.
		if info, err := sniffImage(bytes.NewReader(raw)); err == nil {
			if info.Format == "" || info.Width <= 0 || info.Height <= 0 {
				t.Fatalf("sniffImage returned incomplete info: %+v", info)
			}
		}

		// 2. End-to-end ImageInfo with in-memory transport returning raw bytes on both requests.
		var queries []string
		st := New(conf.QiNiu{
			Enable:    true,
			Bucket:    "demo",
			Uri:       "https://cdn.example.com",
			AccessKey: "ak-fuzz",
			SecretKey: "sk-fuzz",
		})
		st.httpClient = &http.Client{
			Transport: qiniuRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				queries = append(queries, r.URL.RawQuery)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(raw)),
					Request:    r,
				}, nil
			}),
		}

		info, err := st.ImageInfo("images/avatar.png")
		if len(queries) > 0 && !strings.HasPrefix(queries[0], "imageInfo") {
			t.Fatalf("imageInfo must be the first query param (BUG-114), got %q", queries[0])
		}
		if err != nil {
			if !apperr.IsCode(err, apperr.CodeStorageImageInfoInvalid) {
				t.Fatalf("unexpected error code: %v", err)
			}
			if strings.Contains(err.Error(), "invalid character") {
				t.Fatalf("raw JSON decoder error leaked into user message: %q", err.Error())
			}
			return
		}
		if info.Format == "" || info.Width < 0 || info.Height < 0 {
			t.Fatalf("invalid ImageInfo success: %+v", info)
		}
	})
}
