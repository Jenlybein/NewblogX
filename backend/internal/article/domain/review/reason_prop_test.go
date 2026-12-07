package review_test

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/article/domain/review"
	"myblogx/internal/testkit/proptest"
)

var validReasonCodes = []review.ReasonCode{
	review.ReasonQuality,
	review.ReasonCompliance,
	review.ReasonIncomplete,
	review.ReasonFormat,
	review.ReasonOther,
	review.ReasonRiskCheck,
}

// TestReviewRejectReasonRoundTripAndNonEmptyProperty verifies BUG-020 (#302):
//   - FormatReason / ParseReason form an exact round-trip for every known ReasonCode and arbitrary
//     single- or multi-line notes (modulo surrounding whitespace).
//   - ReasonText NEVER renders an empty/whitespace-only string (falling back to ReasonMissingFallback
//     for blank inputs) and preserves legacy free-text reasons verbatim without exposing raw enum codes.
func TestReviewRejectReasonRoundTripAndNonEmptyProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		code := rapid.SampledFrom(validReasonCodes).Draw(rt, "code")
		noteLines := rapid.SliceOfN(
			rapid.OneOf(
				rapid.SampledFrom([]string{"", "   ", "\t", "补充说明", "请补充代码示例", "排版问题：段落过长"}),
				rapid.StringMatching(`[a-zA-Z0-9\p{Han} ]{0,20}`),
			),
			0, 4,
		).Draw(rt, "noteLines")
		rawNote := strings.Join(noteLines, "\n")
		trimmedNote := strings.TrimSpace(rawNote)

		encoded := review.FormatReason(code, rawNote)
		gotCode, gotNote := review.ParseReason(encoded)
		if gotCode != code {
			rt.Fatalf("ParseReason code mismatch: want=%q got=%q (encoded=%q)", code, gotCode, encoded)
		}
		if gotNote != trimmedNote {
			rt.Fatalf("ParseReason note mismatch: want=%q got=%q (encoded=%q)", trimmedNote, gotNote, encoded)
		}

		rendered := review.ReasonText(encoded)
		if strings.TrimSpace(rendered) == "" {
			rt.Fatalf("ReasonText returned blank for encoded=%q", encoded)
		}
		label := code.Label()
		if !strings.HasPrefix(rendered, label) {
			rt.Fatalf("ReasonText(%q)=%q missing label prefix %q", encoded, rendered, label)
		}
		if trimmedNote == "" && rendered != label {
			rt.Fatalf("code-only ReasonText: want=%q got=%q", label, rendered)
		}
		if trimmedNote != "" && rendered != label+"："+trimmedNote {
			rt.Fatalf("code+note ReasonText: want=%q got=%q", label+"："+trimmedNote, rendered)
		}

		// Blank/whitespace input always falls back to ReasonMissingFallback.
		ws := rapid.StringMatching(`[ \t\r\n]{0,12}`).Draw(rt, "ws")
		if fb := review.ReasonText(ws); fb != review.ReasonMissingFallback {
			rt.Fatalf("blank ReasonText(%q)=%q, want fallback %q", ws, fb, review.ReasonMissingFallback)
		}

		// Arbitrary legacy free text whose first line is not a known ReasonCode stays verbatim.
		legacy := "legacy_" + rapid.StringMatching(`[a-z0-9\p{Han}]{1,12}`).Draw(rt, "legacy")
		if lc, ln := review.ParseReason(legacy); lc != "" || ln != legacy {
			rt.Fatalf("legacy free text misparsed: code=%q note=%q", lc, ln)
		}
		if lr := review.ReasonText("  " + legacy + " \n"); lr != legacy {
			rt.Fatalf("legacy ReasonText mismatch: want=%q got=%q", legacy, lr)
		}
	})
}
