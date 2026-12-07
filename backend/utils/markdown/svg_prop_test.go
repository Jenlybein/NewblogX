package markdown_test

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/platform/cdc/imageref"
	"myblogx/internal/testkit/proptest"
	"myblogx/utils/markdown"
)

// TestInlineSvgSanitizationProperty verifies BUG-004 (#141 / #134):
// whitelisted inline <svg> drawing elements survive MdToSafe round-trips, dangerous executable
// SVG elements/event attributes (<script>, <foreignObject>, onload/onclick/onerror) are stripped,
// inner SVG labels (<title>/<desc>/<text>) do not leak into MdToText / MdToTextParagraph abstracts,
// narrative prose & captions are preserved, and inline SVG is never counted as an image reference.
func TestInlineSvgSanitizationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		shape := rapid.SampledFrom([]string{
			`<rect width="10" height="10"/>`,
			`<circle cx="5" cy="5" r="4"/>`,
			`<line x1="0" y1="0" x2="10" y2="10"/>`,
			`<path d="M0 0 L10 10"/>`,
		}).Draw(rt, "shape")
		labelToken := fmt.Sprintf("svglabel%d", rapid.IntRange(100, 9999).Draw(rt, "label"))
		titleToken := fmt.Sprintf("svgtitle%d", rapid.IntRange(100, 9999).Draw(rt, "title"))
		captionToken := fmt.Sprintf("caption%d", rapid.IntRange(100, 9999).Draw(rt, "caption"))
		bodyToken := fmt.Sprintf("bodytext%d", rapid.IntRange(100, 9999).Draw(rt, "body"))
		injectDanger := rapid.Bool().Draw(rt, "injectDanger")

		danger := ""
		dangerAttr := ""
		if injectDanger {
			danger = rapid.SampledFrom([]string{
				`<script>alert(1)</script>`,
				`<foreignObject><div>evil</div></foreignObject>`,
				`<animate attributeName="x" from="0" to="10"/>`,
			}).Draw(rt, "danger")
			dangerAttr = rapid.SampledFrom([]string{
				` onload="alert(1)"`,
				` onclick="alert(2)"`,
				` onerror="alert(3)"`,
			}).Draw(rt, "dangerAttr")
		}

		src := fmt.Sprintf(
			"<div class=\"svg-block\">\n\n<svg viewBox=\"0 0 10 10\"%s><title>%s</title><text>%s</text>%s%s</svg>\n\n<center>%s</center>\n\n</div>\n\n%s\n",
			dangerAttr, titleToken, labelToken, shape, danger, captionToken, bodyToken,
		)

		safe := markdown.MdToSafe(src)
		lowerSafe := strings.ToLower(safe)

		if !strings.Contains(lowerSafe, "<svg") {
			rt.Fatalf("whitelisted <svg> was dropped:\nsrc=%q\nsafe=%q", src, safe)
		}
		for _, forbidden := range []string{"<script", "<foreignobject", "<animate", "onload=", "onclick=", "onerror="} {
			if strings.Contains(lowerSafe, forbidden) {
				rt.Fatalf("dangerous SVG payload %q survived MdToSafe:\nsrc=%q\nsafe=%q", forbidden, src, safe)
			}
		}
		if twice := markdown.MdToSafe(safe); twice != safe {
			rt.Fatalf("MdToSafe not idempotent on inline SVG:\nonce=%q\ntwice=%q", safe, twice)
		}

		abstract := markdown.MdToText(safe)
		head := markdown.MdToTextParagraph(safe)
		for _, leaked := range []string{labelToken, titleToken} {
			if strings.Contains(abstract, leaked) || strings.Contains(head, leaked) {
				rt.Fatalf("SVG internal text %q leaked into abstract=%q head=%q", leaked, abstract, head)
			}
		}
		for _, kept := range []string{captionToken, bodyToken} {
			if !strings.Contains(abstract, kept) {
				rt.Fatalf("narrative text %q dropped from abstract=%q", kept, abstract)
			}
		}
		if urls := imageref.ParseMarkdownImageURLs(safe); len(urls) != 0 {
			rt.Fatalf("inline SVG should not produce image refs, got %v", urls)
		}
	})
}

// FuzzInlineSvgMarkdown fuzzes inline SVG sanitization and downstream text/image-ref extraction (BUG-004).
func FuzzInlineSvgMarkdown(f *testing.F) {
	f.Add(svgFigureSource)
	f.Add(`<svg onload="alert(1)"><script>alert(1)</script><foreignObject><iframe src="javascript:alert(1)"></iframe></foreignObject><rect width="10" height="10"/></svg>`)
	f.Add(`<svg><title>nested<svg><text>deep</text></svg></title></svg>`)
	f.Add(`<svg viewBox="0 0 100 100"><a href="javascript:alert(1)"><text>click</text></a></svg>`)
	f.Add(`<div class="svg-block"><svg>`)
	f.Add(`0<sCript`)

	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 16<<10 {
			return
		}
		safe := markdown.MdToSafe(input)
		html := markdown.MdToHTMLSafe(input)
		_ = markdown.MdToText(safe)
		_ = markdown.MdToTextParagraph(safe)
		_ = imageref.ParseMarkdownImageURLs(safe)

		lowerHTML := strings.ToLower(html)
		if strings.Contains(lowerHTML, "<script") {
			t.Fatalf("<script survived MdToHTMLSafe: in=%q html=%q", input, html)
		}
		if strings.Contains(lowerHTML, "<foreignobject") {
			t.Fatalf("<foreignObject survived MdToHTMLSafe: in=%q html=%q", input, html)
		}
		// Rendered safe markdown must also strip executable tags when converted to HTML.
		safeHTML := strings.ToLower(markdown.MdToHTMLSafe(safe))
		if strings.Contains(safeHTML, "<script") || strings.Contains(safeHTML, "<foreignobject") {
			t.Fatalf("dangerous tag survived MdToSafe -> MdToHTMLSafe: in=%q safe=%q html=%q", input, safe, safeHTML)
		}
	})
}
