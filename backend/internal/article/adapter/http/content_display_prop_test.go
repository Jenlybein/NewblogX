package http_test

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/platform/imagedisplay"
	"myblogx/internal/testkit/proptest"
)

// TestContentDisplayImageRewriteProperty verifies BUG-037 (#422 / #414):
//   - Owned media images that pass review receive the configured style suffix.
//   - Owned media images that fail review are replaced with an unavailable placeholder and their URL
//     never leaks into the display HTML.
//   - External images and owned URLs carrying query strings are preserved verbatim.
//   - Surrounding prose is untouched and the source markdown/HTML string is never mutated.
func TestContentDisplayImageRewriteProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(rt, "n")
		style := rapid.SampledFrom([]string{"content", "webp", "article"}).Draw(rt, "style")

		type imgSpec struct {
			kind    int // 0=owned-visible, 1=owned-hidden, 2=external-with-query, 3=owned-nonprefix, 4=owned-hidden-with-query
			url     string
			altText string
		}
		specs := make([]imgSpec, 0, n)
		visible := make(map[string]bool)
		var b strings.Builder

		for i := 0; i < n; i++ {
			kind := rapid.IntRange(0, 4).Draw(rt, fmt.Sprintf("kind_%d", i))
			slug := fmt.Sprintf("img%d_%s", i, rapid.StringMatching(`[a-z0-9]{3,8}`).Draw(rt, fmt.Sprintf("slug_%d", i)))
			prose := fmt.Sprintf("para%d", i)
			b.WriteString("<p>" + prose + "</p>")

			var rawURL string
			switch kind {
			case 0:
				rawURL = testMediaBase + "/myblogx/images/20261102/" + slug
				visible[rawURL] = true
			case 1:
				rawURL = testMediaBase + "/myblogx/images/20261102/" + slug
				visible[rawURL] = false
			case 2:
				rawURL = "https://cdn.other.example/" + slug + ".png?v=1&w=640"
			case 3:
				rawURL = testMediaBase + "/static/other/" + slug + ".png?k=2"
			case 4:
				// Query parameters on an unapproved owned image must NOT bypass the review gate.
				rawURL = testMediaBase + "/myblogx/images/20261102/" + slug + "?x=1"
				visible[rawURL] = false
			}
			specs = append(specs, imgSpec{kind: kind, url: rawURL, altText: slug})
			b.WriteString(fmt.Sprintf(`<img src="%s" alt="%s">`, rawURL, slug))
		}

		orig := b.String()
		origCopy := strings.Clone(orig)
		out := displayForContent(orig, visible, style)

		if orig != origCopy {
			rt.Fatalf("source string was mutated")
		}
		for i, sp := range specs {
			prose := fmt.Sprintf("<p>para%d</p>", i)
			if !strings.Contains(out, prose) {
				rt.Fatalf("surrounding prose %q dropped from %q", prose, out)
			}
			switch sp.kind {
			case 0:
				wantStyled := sp.url + "-" + style
				if !strings.Contains(out, wantStyled) {
					rt.Fatalf("approved own image missing style %q in %q", wantStyled, out)
				}
			case 1, 4:
				if strings.Contains(out, sp.url) {
					rt.Fatalf("unapproved own image URL %q leaked into display HTML %q", sp.url, out)
				}
				if !strings.Contains(out, "image-unavailable") {
					rt.Fatalf("unapproved own image missing placeholder in %q", out)
				}
			case 2, 3:
				wantAttr := fmt.Sprintf(`src="%s"`, sp.url)
				if !strings.Contains(out, wantAttr) {
					rt.Fatalf("external/non-prefix image %q was altered in %q", sp.url, out)
				}
			}
		}
	})
}

// FuzzContentDisplayImageRewrite fuzzes HTML <img src> extraction and display rewriting (BUG-037).
func FuzzContentDisplayImageRewrite(f *testing.F) {
	f.Add(`<p>hello</p><img src="https://image.example.com/myblogx/images/20261102/aaa" alt="a">`)
	f.Add(`<img src="https://image.example.com/myblogx/images/20261102/bbb?token=1"><img src="https://other.com/x.png">`)
	f.Add(`<img src='https://image.example.com/myblogx/images/20261102/aaa'/><IMG SRC="https://image.example.com/myblogx/images/20261102/bbb">`)
	f.Add(`<img alt="no src"><img src=""><p>unclosed`)
	f.Add(`<p>İstanbul</p><img alt="İ" src="https://image.example.com/myblogx/images/20261102/aaa">`)
	f.Add(`<p>İstanbul</p><IMG ALT="İ" SRC="https://image.example.com/myblogx/images/20261102/bbb">`)

	f.Fuzz(func(t *testing.T, html string) {
		if len(html) > 16<<10 {
			return
		}
		vis := map[string]bool{
			testImgA: true,
			testImgB: false,
		}
		out := displayForContent(html, vis, "content")
		// Hidden owned image must not remain as a rewritten <img src="testImgB">.
		for _, src := range imagedisplay.ExtractImgSrcs(out) {
			if src == testImgB {
				t.Fatalf("blocked owned image %q survived rewrite in %q", testImgB, out)
			}
		}
	})
}

// TestContentDisplayImageRewriteUnicodeExpansion verifies that characters whose Unicode
// strings.ToLower changes byte length (e.g., Turkish 'İ' U+0130: 2B -> 3B, 'Ⱥ' U+023A: 2B -> 3B)
// and invalid UTF-8 bytes never panic or misalign HTML slicing when rewriting <img src>.
func TestContentDisplayImageRewriteUnicodeExpansion(t *testing.T) {
	t.Parallel()
	vis := map[string]bool{
		testImgA: true,
		testImgB: false,
	}
	in := `<p>İstanbul Ⱥ</p><img alt="İzmir" src="` + testImgA + `"><IMG ALT="İ" SRC="` + testImgB + `">`
	out := displayForContent(in, vis, "content")
	if !strings.Contains(out, `<p>İstanbul Ⱥ</p>`) {
		t.Fatalf("prefix prose corrupted: %q", out)
	}
	if !strings.Contains(out, `<img alt="İzmir" src="`+testImgA+`-content">`) {
		t.Fatalf("approved image corrupted or missing style suffix: %q", out)
	}
	if strings.Contains(out, testImgB) || !strings.Contains(out, "image-unavailable") {
		t.Fatalf("blocked image leaked or missing placeholder: %q", out)
	}
	if got := displayForContent("<img \xe2>", vis, "content"); got != "<img \xe2>" {
		t.Fatalf("invalid UTF-8 without src altered unexpectedly: %q", got)
	}
}
