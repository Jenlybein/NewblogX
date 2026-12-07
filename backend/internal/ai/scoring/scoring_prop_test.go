package scoring

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestScoringBarrelPrincipleAndShapeCapsProperty verifies BUG-063:
//   - For any 6-dimension scores in [0, 100], applyShapeCaps guarantees:
//     TotalScore <= min(dimensions) + 15 (weak-link / barrel consistency),
//     short (<100 runes) or sparse (<3 paragraphs) articles are hard-capped
//     at total<=40, completeness<=30, structure<=45, and greeting-only texts
//     are capped at total<=30, completeness<=20.
//   - Missing dimension fallback (missingDimensionScore) stays strictly below 50
//     so an omitted dimension never gets a free pass under the barrel rule.
func TestScoringBarrelPrincipleAndShapeCapsProperty(t *testing.T) {
	if missingDimensionScore >= 50 {
		t.Fatalf("missingDimensionScore=%d must be strictly < 50", missingDimensionScore)
	}
	dimNames := []string{
		DimensionClarity,
		DimensionStructure,
		DimensionCompleteness,
		DimensionReadability,
		DimensionPersuasiveness,
		DimensionLanguage,
	}

	proptest.Check(t, func(rt *rapid.T) {
		dims := make([]ArticleScoreDimension, len(dimNames))
		for i, name := range dimNames {
			dims[i] = ArticleScoreDimension{
				Name:  name,
				Score: rapid.IntRange(0, 100).Draw(rt, "d_"+name),
			}
		}
		artType := rapid.SampledFrom([]string{
			ArticleTypeExpository, ArticleTypeTutorial, ArticleTypeEssay, ArticleTypeReview,
		}).Draw(rt, "artType")

		shapeKind := rapid.IntRange(0, 3).Draw(rt, "shapeKind") // 0=normal, 1=short, 2=fewParas, 3=greeting
		var shape contentShape
		switch shapeKind {
		case 0:
			shape = contentShape{
				Runes:      rapid.IntRange(shapeShortRunes, 5000).Draw(rt, "runes"),
				Paragraphs: rapid.IntRange(shapeMinParagraphs, 50).Draw(rt, "paras"),
			}
		case 1:
			shape = contentShape{
				Runes:      rapid.IntRange(0, shapeShortRunes-1).Draw(rt, "runes"),
				Paragraphs: rapid.IntRange(shapeMinParagraphs, 10).Draw(rt, "paras"),
			}
		case 2:
			shape = contentShape{
				Runes:      rapid.IntRange(shapeShortRunes, 1000).Draw(rt, "runes"),
				Paragraphs: rapid.IntRange(0, shapeMinParagraphs-1).Draw(rt, "paras"),
			}
		case 3:
			shape = contentShape{Runes: 30, Paragraphs: 1, Greeting: true}
		}

		resp := &ArticleScoreResponse{
			ArticleType: artType,
			Dimensions:  dims,
			TotalScore:  calculateWeightedScore(dims, artType),
		}
		capped := applyShapeCaps(resp, shape)

		lowest := 100
		dimMap := make(map[string]int, len(resp.Dimensions))
		for _, d := range resp.Dimensions {
			dimMap[d.Name] = d.Score
			if d.Score < lowest {
				lowest = d.Score
			}
		}
		if resp.TotalScore > lowest+capBelowLowestDimension {
			rt.Fatalf("barrel ceiling violated: total=%d lowest=%d (dims=%v)", resp.TotalScore, lowest, dimMap)
		}

		switch shapeKind {
		case 0:
			if capped {
				rt.Fatal("normal shape should not report hard-capped")
			}
		case 1, 2:
			if !capped || resp.TotalScore > capShortTotal || dimMap[DimensionCompleteness] > capShortCompleteness || dimMap[DimensionStructure] > capShortStructure {
				rt.Fatalf("short/sparse cap failed: capped=%v total=%d dims=%v", capped, resp.TotalScore, dimMap)
			}
		case 3:
			if !capped || resp.TotalScore > capGreetingTotal || dimMap[DimensionCompleteness] > capGreetingCompleteness {
				rt.Fatalf("greeting cap failed: capped=%v total=%d dims=%v", capped, resp.TotalScore, dimMap)
			}
		}
	})
}

// TestPrepareArticleForScoringCodeFencePlaceholderProperty verifies BUG-064:
//   - Any fenced code block in a tutorial article is replaced with "代码示例已省略"
//     while preserving prose tokens outside fences (never dropping prose or panicking).
//   - skills/scoring/SKILL.md carries the corresponding non-penalty directive for
//     "代码示例已省略" so omitted code blocks do not crash completeness scores.
func TestPrepareArticleForScoringCodeFencePlaceholderProperty(t *testing.T) {
	skillPath := filepath.Join("..", "..", "..", "..", "skills", "scoring", "SKILL.md")
	skillBytes, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	skillText := string(skillBytes)
	if !strings.Contains(skillText, "代码示例已省略") || !strings.Contains(skillText, "completeness") {
		t.Fatalf("skills/scoring/SKILL.md must instruct scorer not to penalize completeness for 代码示例已省略")
	}

	proptest.Check(t, func(rt *rapid.T) {
		nBlocks := rapid.IntRange(1, 5).Draw(rt, "nBlocks")
		var sb strings.Builder
		proseMarkers := make([]string, 0, nBlocks+1)
		for i := 0; i < nBlocks; i++ {
			marker := fmt.Sprintf("PROSETOKEN%d", i)
			proseMarkers = append(proseMarkers, marker)
			lang := rapid.SampledFrom([]string{"go", "ts", "bash", "sql", ""}).Draw(rt, fmt.Sprintf("lang_%d", i))
			codeSecret := fmt.Sprintf("SECRET_CODE_LINE_%d", i)
			fmt.Fprintf(&sb, "第 %d 段说明 %s 的原理与验证方式。\n\n```%s\n%s\n```\n\n", i+1, marker, lang, codeSecret)
		}
		tail := "TAILTOKENEND"
		proseMarkers = append(proseMarkers, tail)
		fmt.Fprintf(&sb, "总结 %s 完成。\n", tail)

		_, cleaned, _ := prepareArticleForScoring("教程标题", sb.String())
		if count := strings.Count(cleaned, "代码示例已省略"); count != nBlocks {
			rt.Fatalf("placeholder count=%d want=%d (cleaned=%q)", count, nBlocks, cleaned)
		}
		for _, m := range proseMarkers {
			if !strings.Contains(cleaned, m) {
				rt.Fatalf("prose token %q was dropped by code-fence stripping: %q", m, cleaned)
			}
		}
		if strings.Contains(cleaned, "SECRET_CODE_LINE_") {
			rt.Fatalf("fenced code leaked into cleaned prose: %q", cleaned)
		}
	})
}
