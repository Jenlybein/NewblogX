package contentfilter_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"

	"myblogx/internal/platform/contentfilter"
	"myblogx/internal/testkit/proptest"
)

var zeroWidthRunes = []rune{
	'\u200B', // ZERO WIDTH SPACE
	'\u200C', // ZERO WIDTH NON-JOINER
	'\u200D', // ZERO WIDTH JOINER
	'\u2060', // WORD JOINER
	'\uFEFF', // BOM
	'\u180E', // MONGOLIAN VOWEL SEPARATOR
}

var sepRunes = []rune{
	' ', '\t', '\u3000', '、', '.', '-', '_', '/', '!', '！',
	'\u200B', '\u200C', '\u200D', '\u2060', '\uFEFF', '\u180E',
}

func genCategory() *rapid.Generator[contentfilter.Category] {
	return rapid.SampledFrom(contentfilter.AllCategories)
}

func genTier() *rapid.Generator[contentfilter.Tier] {
	return rapid.SampledFrom([]contentfilter.Tier{contentfilter.TierBlock, contentfilter.TierWatch})
}

func genASCIILowerWord() *rapid.Generator[string] {
	return rapid.StringMatching(`[a-z]{2,6}`)
}

func genCJKToken(minLen, maxLen int) *rapid.Generator[string] {
	alphabet := []rune("冰毒枪爆赌博诈欺假证发票雷管药丸迷魂暗网翻墙测试普通安全")
	return rapid.Map(rapid.SliceOfN(rapid.SampledFrom(alphabet), minLen, maxLen), func(rs []rune) string {
		return string(rs)
	})
}

func toFullwidthUpper(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return rune(0xFF21 + (r - 'a'))
	}
	if r >= 'A' && r <= 'Z' {
		return rune(0xFF21 + (r - 'A'))
	}
	return r
}

func toFullwidthLower(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return rune(0xFF41 + (r - 'a'))
	}
	if r >= 'A' && r <= 'Z' {
		return rune(0xFF41 + (r - 'A'))
	}
	return r
}

func obfuscateWord(rt *rapid.T, word string) string {
	rs := []rune(word)
	var b strings.Builder
	for i, r := range rs {
		if r >= 'a' && r <= 'z' {
			mode := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("case_%d", i))
			switch mode {
			case 0:
				b.WriteRune(r)
			case 1:
				b.WriteRune(r - ('a' - 'A'))
			case 2:
				b.WriteRune(toFullwidthLower(r))
			case 3:
				b.WriteRune(toFullwidthUpper(r))
			}
		} else {
			b.WriteRune(r)
		}
		if i < len(rs)-1 {
			nSep := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("nsep_%d", i))
			for j := 0; j < nSep; j++ {
				b.WriteRune(rapid.SampledFrom(sepRunes).Draw(rt, fmt.Sprintf("sep_%d_%d", i, j)))
			}
		}
	}
	return b.String()
}

func countReplacedStarRuns(orig, masked string) int {
	or := []rune(orig)
	mr := []rune(masked)
	runs := 0
	inRun := false
	for i := range or {
		replaced := mr[i] == '*' && (or[i] != '*' || inRun)
		if mr[i] != or[i] {
			if !inRun {
				runs++
				inRun = true
			}
		} else if !replaced {
			inRun = false
		}
	}
	return runs
}

func assertSnippetBounds(rt *rapid.T, res contentfilter.Result) {
	for _, h := range res.Hits {
		for _, sn := range h.Snippets {
			snLen := utf8.RuneCountInString(sn.Text)
			if sn.Start < 0 || sn.End <= sn.Start || sn.End > snLen {
				rt.Fatalf("invalid snippet bounds [%d,%d) for len=%d text=%q word=%q",
					sn.Start, sn.End, snLen, sn.Text, h.Word)
			}
		}
	}
}

// TestEngineFullwidthAndObfuscationProperty verifies BUG-041, INV-PURE-003, and INV-PURE-004:
// obfuscating ASCII/CJK words with uppercase, fullwidth uppercase ('Ａ'..'Ｚ'), fullwidth lowercase,
// zero-width characters, fullwidth spaces, or punctuation separators never bypasses matching;
// output keeps exact rune length and valid snippet spans.
func TestEngineFullwidthAndObfuscationProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		word := rapid.OneOf(genASCIILowerWord(), genCJKToken(2, 4)).Draw(rt, "word")
		dictVariant := obfuscateWord(rt, word)
		// Ensure dictionary entry uses halfwidth lowercase or obfuscated fullwidth/case form.
		useObfuscatedDict := rapid.Bool().Draw(rt, "obfDict")
		entryWord := word
		if useObfuscatedDict {
			entryWord = dictVariant
		}

		engine, err := contentfilter.NewEngine([]contentfilter.Word{
			{Word: entryWord, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryFraud},
		}, nil)
		if err != nil {
			rt.Fatalf("NewEngine failed for %q: %v", entryWord, err)
		}

		prefix := rapid.SampledFrom([]string{"", "你好", "123 ", "前缀：", "【正文】"}).Draw(rt, "prefix")
		suffix := rapid.SampledFrom([]string{"", "世界", " 456", "。结束", "】"}).Draw(rt, "suffix")
		target := obfuscateWord(rt, word)
		text := prefix + target + suffix

		res := engine.Filter(text)
		if utf8.RuneCountInString(res.Masked) != utf8.RuneCountInString(text) {
			rt.Fatalf("rune length changed: in=%d out=%d text=%q masked=%q",
				utf8.RuneCountInString(text), utf8.RuneCountInString(res.Masked), text, res.Masked)
		}
		if res.MaskedSpans < 1 {
			rt.Fatalf("obfuscated word bypassed filter: dict=%q base=%q target=%q text=%q masked=%q",
				entryWord, word, target, text, res.Masked)
		}
		if len(res.Hits) == 0 || !res.Hits[0].Masked {
			rt.Fatalf("expected masked hit for dict=%q target=%q, got hits=%+v", entryWord, target, res.Hits)
		}
		assertSnippetBounds(rt, res)

		// Explicit fullwidth uppercase equivalence (INV-PURE-004: "ＶＰＮ" == "vpn").
		if word == strings.ToLower(word) {
			var fw strings.Builder
			for _, r := range word {
				fw.WriteRune(toFullwidthUpper(r))
			}
			fwRes := engine.Filter(fw.String())
			if fwRes.MaskedSpans != 1 || fwRes.Masked != strings.Repeat("*", utf8.RuneCountInString(word)) {
				rt.Fatalf("fullwidth uppercase bypassed filter: dict=%q fw=%q got=%+v", entryWord, fw.String(), fwRes)
			}
		}
	})
}

// TestEngineNormalizationIdempotenceProperty verifies INV-PURE-004 via the public Engine boundary:
// an engine built with halfwidth lowercase behaves identically to one built with fullwidth uppercase
// across arbitrary mixed-width/case/zero-width ASCII inputs.
func TestEngineNormalizationIdempotenceProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		base := genASCIILowerWord().Draw(rt, "base")
		var fwUpper strings.Builder
		for _, r := range base {
			fwUpper.WriteRune(toFullwidthUpper(r))
		}
		eHalf, err := contentfilter.NewEngine([]contentfilter.Word{
			{Word: base, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryPolitics},
		}, nil)
		if err != nil {
			rt.Fatalf("NewEngine(half) failed: %v", err)
		}
		eFull, err := contentfilter.NewEngine([]contentfilter.Word{
			{Word: fwUpper.String(), Tier: contentfilter.TierBlock, Category: contentfilter.CategoryPolitics},
		}, nil)
		if err != nil {
			rt.Fatalf("NewEngine(full) failed: %v", err)
		}

		// Random mixed ASCII + fullwidth uppercase/lowercase + zero-width text.
		chunks := rapid.SliceOfN(rapid.OneOf(
			rapid.Just(base),
			rapid.Just(strings.ToUpper(base)),
			rapid.Just(fwUpper.String()),
			rapid.Map(rapid.SampledFrom(zeroWidthRunes), func(r rune) string { return string(r) }),
			rapid.SampledFrom([]string{" ", "\u3000", "x", "Ｘ", "ｙ", "Z", "中文", "。"}),
		), 0, 12).Draw(rt, "chunks")
		text := strings.Join(chunks, "")

		rHalf := eHalf.Filter(text)
		rFull := eFull.Filter(text)
		if rHalf.Masked != rFull.Masked || rHalf.MaskedSpans != rFull.MaskedSpans {
			rt.Fatalf("halfwidth vs fullwidth-uppercase engine diverged:\nbase=%q fw=%q text=%q\nhalf=%+v\nfull=%+v",
				base, fwUpper.String(), text, rHalf, rFull)
		}
	})
}

// TestMissingRequiredCategoriesProperty verifies BUG-043:
// MissingRequiredCategories reports exactly the required categories (politics, violence)
// with zero entries in deterministic order, and CategoryCounts/FormatCategoryCounts/Hint agree.
func TestMissingRequiredCategoriesProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		presentCats := rapid.SliceOf(genCategory()).Draw(rt, "cats")
		words := make([]contentfilter.Word, len(presentCats))
		wantCount := make(map[contentfilter.Category]int)
		for i, c := range presentCats {
			words[i] = contentfilter.Word{
				Word:     fmt.Sprintf("词条%02d", i),
				Tier:     contentfilter.TierBlock,
				Category: c,
			}
			wantCount[c]++
		}

		counts := contentfilter.CategoryCounts(words)
		sum := 0
		for _, c := range contentfilter.AllCategories {
			if counts[c] != wantCount[c] {
				rt.Fatalf("count mismatch for %s: want=%d got=%d", c, wantCount[c], counts[c])
			}
			sum += counts[c]
		}
		if sum != len(words) {
			rt.Fatalf("counts sum=%d != len(words)=%d", sum, len(words))
		}

		missing := contentfilter.MissingRequiredCategories(words)
		var wantMissing []contentfilter.Category
		for _, req := range contentfilter.RequiredCategories {
			if wantCount[req] == 0 {
				wantMissing = append(wantMissing, req)
			}
		}
		if len(missing) != len(wantMissing) {
			rt.Fatalf("missing len mismatch: want=%v got=%v", wantMissing, missing)
		}
		for i := range wantMissing {
			if missing[i] != wantMissing[i] {
				rt.Fatalf("missing[%d]: want=%s got=%s", i, wantMissing[i], missing[i])
			}
		}

		hint := contentfilter.CategoryCoverageHint(missing)
		if len(missing) == 0 && hint != "" {
			rt.Fatalf("expected empty hint when complete, got %q", hint)
		}
		for _, m := range missing {
			if !strings.Contains(hint, string(m)) {
				rt.Fatalf("hint %q missing category %q", hint, m)
			}
		}

		formatted := contentfilter.FormatCategoryCounts(counts)
		parts := strings.Split(formatted, " ")
		if len(parts) != len(contentfilter.AllCategories) {
			rt.Fatalf("formatted parts=%d != %d: %q", len(parts), len(contentfilter.AllCategories), formatted)
		}
		for i, c := range contentfilter.AllCategories {
			wantPart := fmt.Sprintf("%s=%d", c, counts[c])
			if parts[i] != wantPart {
				rt.Fatalf("formatted[%d]: want=%q got=%q", i, wantPart, parts[i])
			}
		}
	})
}

// TestNormalizeWordsIdempotentAndStrictProperty verifies BUG-041 and BUG-046:
// NormalizeWords trims whitespace, drops blanks, deduplicates case-insensitively keeping first spelling,
// never silently truncates valid entries, rejects invalid entries as a batch, and is idempotent.
func TestNormalizeWordsIdempotentAndStrictProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(0, 60).Draw(rt, "n")
		raw := make([]contentfilter.Word, 0, n)
		firstSeen := make(map[string]contentfilter.Word)
		var order []string
		for i := 0; i < n; i++ {
			if rapid.IntRange(0, 6).Draw(rt, fmt.Sprintf("blank_%d", i)) == 0 {
				raw = append(raw, contentfilter.Word{Word: "   \t ", Tier: "invalid", Category: "invalid"})
				continue
			}
			token := rapid.OneOf(
				rapid.SampledFrom([]string{"AbCd", "abcd", "ABCD", "测试词", "违禁品", "vpn", "VPN"}),
				rapid.StringMatching(`[A-Za-z]{2,5}`),
			).Draw(rt, fmt.Sprintf("tok_%d", i))
			tier := genTier().Draw(rt, fmt.Sprintf("tier_%d", i))
			cat := genCategory().Draw(rt, fmt.Sprintf("cat_%d", i))
			raw = append(raw, contentfilter.Word{Word: " " + token + "\t", Tier: tier, Category: cat})
			key := strings.ToLower(token)
			if _, ok := firstSeen[key]; !ok {
				firstSeen[key] = contentfilter.Word{Word: token, Tier: tier, Category: cat}
				order = append(order, key)
			}
		}

		out, err := contentfilter.NormalizeWords(raw)
		if err != nil {
			rt.Fatalf("unexpected error on valid batch: %v", err)
		}
		if len(out) != len(order) {
			rt.Fatalf("expected %d unique words without truncation, got %d", len(order), len(out))
		}
		for i, k := range order {
			if out[i] != firstSeen[k] {
				rt.Fatalf("word[%d]: want=%+v got=%+v", i, firstSeen[k], out[i])
			}
		}

		twice, err := contentfilter.NormalizeWords(out)
		if err != nil {
			rt.Fatalf("second NormalizeWords failed: %v", err)
		}
		if len(twice) != len(out) {
			rt.Fatalf("not idempotent: len %d -> %d", len(out), len(twice))
		}
		for i := range out {
			if twice[i] != out[i] {
				rt.Fatalf("not idempotent at %d: %+v vs %+v", i, out[i], twice[i])
			}
		}
	})
}

// TestMaskedSpansExcludesWhitelistAndMergesOverlapProperty verifies BUG-047 & INV-PURE-003:
// MaskedSpans counts ONLY disjoint merged replaced intervals (excluding whitelisted hits and
// collapsing overlapping/adjacent matches), never raw len(hit.Snippets).
func TestMaskedSpansExcludesWhitelistAndMergesOverlapProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		words := []contentfilter.Word{
			{Word: "abc", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryDrugs},
			{Word: "bcd", Tier: contentfilter.TierWatch, Category: contentfilter.CategoryFraud},
			{Word: "xy", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
		}
		useWhite := rapid.Bool().Draw(rt, "useWhite")
		var white []string
		if useWhite {
			white = []string{"safeabcd", "okxy"}
		}
		engine, err := contentfilter.NewEngine(words, white)
		if err != nil {
			rt.Fatalf("NewEngine failed: %v", err)
		}

		// Use segments free of '*' so replaced runs can be counted directly.
		segs := rapid.SliceOfN(rapid.SampledFrom([]string{
			"abcd", "abc", "bcd", "xy", "safeabcd", "okxy", "12", "hello", "中文", " ", "、",
		}), 0, 12).Draw(rt, "segs")
		text := strings.Join(segs, "|")

		res := engine.Filter(text)
		assertSnippetBounds(rt, res)
		if utf8.RuneCountInString(res.Masked) != utf8.RuneCountInString(text) {
			rt.Fatalf("rune length mismatch for %q", text)
		}

		totalSnippets := 0
		anyHitMasked := false
		for _, h := range res.Hits {
			totalSnippets += len(h.Snippets)
			if h.Masked {
				anyHitMasked = true
			}
		}
		if res.MaskedSpans > totalSnippets {
			rt.Fatalf("MaskedSpans=%d exceeded totalSnippets=%d for %q", res.MaskedSpans, totalSnippets, text)
		}
		if (res.MaskedSpans > 0) != anyHitMasked {
			rt.Fatalf("MaskedSpans=%d inconsistent with anyHitMasked=%v for %q", res.MaskedSpans, anyHitMasked, text)
		}
		if (res.Masked != text) != (res.MaskedSpans > 0) {
			rt.Fatalf("text modification inconsistent with MaskedSpans=%d: in=%q out=%q", res.MaskedSpans, text, res.Masked)
		}
		gotRuns := countReplacedStarRuns(text, res.Masked)
		if res.MaskedSpans != gotRuns {
			rt.Fatalf("MaskedSpans=%d != disjoint replaced runs=%d (in=%q out=%q)", res.MaskedSpans, gotRuns, text, res.Masked)
		}
	})
}

// TestTwoLayerWhitelistPhraseVsWordProperty verifies BUG-048:
// word-level whitelist exempts every occurrence, while phrase-level whitelist exempts ONLY
// occurrences fully enclosed inside the safe phrase without exempting standalone occurrences.
func TestTwoLayerWhitelistPhraseVsWordProperty(t *testing.T) {
	// Include real historical false-positive corpus examples alongside randomized roots.
	knownPairs := [][2]string{
		{"套接", "安全套接层"},
		{"炸弹", "fork 炸弹"},
		{"军刀", "瑞士军刀"},
		{"冰毒", "冰毒科普"},
	}

	proptest.Check(t, func(rt *rapid.T) {
		var root, phrase string
		if rapid.Bool().Draw(rt, "useKnown") {
			pair := rapid.SampledFrom(knownPairs).Draw(rt, "pair")
			root, phrase = pair[0], pair[1]
		} else {
			root = rapid.StringMatching(`[a-f]{2,4}`).Draw(rt, "root")
			pre := rapid.StringMatching(`[m-q]{2,3}`).Draw(rt, "pre")
			suf := rapid.StringMatching(`[r-z]{2,3}`).Draw(rt, "suf")
			phrase = pre + root + suf
		}

		dict := []contentfilter.Word{{Word: root, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence}}

		// Phrase-level whitelist: exempt inside phrase, STILL masked standalone.
		ePhrase, err := contentfilter.NewEngine(dict, contentfilter.MergeWhitelist(nil, []string{phrase}))
		if err != nil {
			rt.Fatalf("NewEngine(phrase) failed: %v", err)
		}
		onlyPhrase := ePhrase.Filter("前文 " + phrase + " 后文")
		if onlyPhrase.MaskedSpans != 0 || onlyPhrase.Masked != "前文 "+phrase+" 后文" {
			rt.Fatalf("phrase whitelist failed to exempt %q: got=%+v", phrase, onlyPhrase)
		}
		if len(onlyPhrase.Hits) != 1 || onlyPhrase.Hits[0].Masked {
			rt.Fatalf("whitelisted phrase hit should still be audited with Masked=false: got=%+v", onlyPhrase.Hits)
		}

		mixed := "甲" + phrase + "乙" + root + "丙"
		mixedRes := ePhrase.Filter(mixed)
		if mixedRes.MaskedSpans != 1 {
			rt.Fatalf("expected exactly 1 masked span for standalone %q alongside phrase %q, got %+v", root, phrase, mixedRes)
		}
		if !strings.Contains(mixedRes.Masked, phrase) {
			rt.Fatalf("safe phrase %q was corrupted in %q", phrase, mixedRes.Masked)
		}
		if len(mixedRes.Hits) != 1 || !mixedRes.Hits[0].Masked {
			rt.Fatalf("expected Masked=true when standalone occurrence exists: got=%+v", mixedRes.Hits)
		}

		// Word-level whitelist: exempts both phrase and standalone.
		eWord, err := contentfilter.NewEngine(dict, contentfilter.MergeWhitelist([]string{root}, nil))
		if err != nil {
			rt.Fatalf("NewEngine(word) failed: %v", err)
		}
		wordRes := eWord.Filter(mixed)
		if wordRes.MaskedSpans != 0 || wordRes.Masked != mixed {
			rt.Fatalf("word whitelist should exempt every occurrence of %q: got=%+v", root, wordRes)
		}
	})
}

// TestCountWhitelistThreeWayConsistencyProperty verifies BUG-049:
// CountWhitelist maintains inclusion-exclusion identity Words + Phrases - Duplicates == Total,
// matches len(MergeWhitelist(words, phrases)), and ignores whitespace/blanks/case duplicates.
func TestCountWhitelistThreeWayConsistencyProperty(t *testing.T) {
	genEntry := rapid.OneOf(
		rapid.SampledFrom([]string{"", "   ", "\t", "Foo", "foo", "FOO", "安全套接层", "fork 炸弹", " 瑞士军刀 "}),
		rapid.StringMatching(` ?[A-Za-z]{1,4} ?`),
	)
	proptest.Check(t, func(rt *rapid.T) {
		words := rapid.SliceOfN(genEntry, 0, 25).Draw(rt, "words")
		phrases := rapid.SliceOfN(genEntry, 0, 25).Draw(rt, "phrases")

		c := contentfilter.CountWhitelist(words, phrases)
		merged := contentfilter.MergeWhitelist(words, phrases)

		if c.Total != len(merged) {
			rt.Fatalf("Total=%d != len(MergeWhitelist)=%d", c.Total, len(merged))
		}
		if c.Words+c.Phrases-c.Duplicates != c.Total {
			rt.Fatalf("inclusion-exclusion violated: %+v", c)
		}
		minSide := c.Words
		if c.Phrases < minSide {
			minSide = c.Phrases
		}
		if c.Duplicates < 0 || c.Duplicates > minSide {
			rt.Fatalf("Duplicates out of range [0,%d]: %+v", minSide, c)
		}

		// Merging is idempotent and commutative on Total count.
		rev := contentfilter.CountWhitelist(phrases, words)
		if rev.Total != c.Total || rev.Duplicates != c.Duplicates {
			rt.Fatalf("CountWhitelist not symmetric on Total/Duplicates: fwd=%+v rev=%+v", c, rev)
		}
		if twice := contentfilter.MergeWhitelist(merged, merged); len(twice) != len(merged) {
			rt.Fatalf("MergeWhitelist not idempotent: %d -> %d", len(merged), len(twice))
		}
	})
}

// TestEngineStemSubstringMonotonicityProperty verifies the runtime substring monotonicity
// underlying BUG-044 (#442): storing only suffixed variants (stem + suffix) leaves the bare stem
// uncovered, whereas adding the covering stem catches both the bare stem and arbitrary prefix/suffix variants.
func TestEngineStemSubstringMonotonicityProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		stem := rapid.SampledFrom([]string{"仿真气枪", "代开发票", "迷魂药", "假证件"}).Draw(rt, "stem")
		suf1 := rapid.SampledFrom([]string{"出售", "专卖", "包邮", "批发"}).Draw(rt, "suf1")
		suf2 := rapid.SampledFrom([]string{"货到付款", "联系", "代购", "定制"}).Draw(rt, "suf2")
		pre := rapid.SampledFrom([]string{"", "低价", "专业", "测试："}).Draw(rt, "pre")
		tail := rapid.SampledFrom([]string{"", "热线", "官网", "。"}).Draw(rt, "tail")

		variantsOnly, err := contentfilter.NewEngine([]contentfilter.Word{
			{Word: stem + suf1, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
			{Word: stem + suf2, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
		}, nil)
		if err != nil {
			rt.Fatalf("NewEngine(variantsOnly) failed: %v", err)
		}
		if res := variantsOnly.Filter(pre + stem + tail); res.MaskedSpans != 0 {
			rt.Fatalf("variants-only dict unexpectedly matched bare stem %q: %+v", stem, res)
		}

		withStem, err := contentfilter.NewEngine([]contentfilter.Word{
			{Word: stem, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
			{Word: stem + suf1, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
			{Word: stem + suf2, Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
		}, nil)
		if err != nil {
			rt.Fatalf("NewEngine(withStem) failed: %v", err)
		}
		for _, sample := range []string{stem, pre + stem + tail, pre + stem + suf1 + tail, pre + stem + suf2 + tail} {
			if res := withStem.Filter(sample); res.MaskedSpans < 1 {
				rt.Fatalf("dict with covering stem %q missed %q: %+v", stem, sample, res)
			}
		}
	})
}

// FuzzContentFilterEngine fuzzes Engine.Filter with arbitrary strings and UTF-8 edge cases (BUG-041).
func FuzzContentFilterEngine(f *testing.F) {
	f.Add("ＶＰＮ翻墙")
	f.Add("冰\u200b毒")
	f.Add("办、假、证")
	f.Add("冰毒科普与冰毒")
	f.Add("安全套接层与fork 炸弹与瑞士军刀")
	f.Add("\u3000Ｖ\u200cＰ\u200dＮ\ufeff")
	f.Add("")
	f.Add(strings.Repeat("a\u200b", 100))

	engine, err := contentfilter.NewEngine(
		[]contentfilter.Word{
			{Word: "vpn", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryPolitics},
			{Word: "冰毒", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryDrugs},
			{Word: "办假证", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryFakeDocs},
			{Word: "炸弹", Tier: contentfilter.TierBlock, Category: contentfilter.CategoryViolence},
			{Word: "套接", Tier: contentfilter.TierWatch, Category: contentfilter.CategoryFraud},
		},
		[]string{"冰毒科普", "安全套接层", "fork 炸弹"},
	)
	if err != nil {
		f.Fatalf("NewEngine failed: %v", err)
	}

	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 16<<10 {
			return
		}
		res := engine.Filter(text)
		origRunes := []rune(text)
		maskedRunes := []rune(res.Masked)
		if len(maskedRunes) != len(origRunes) {
			t.Fatalf("rune length mismatch: orig=%d masked=%d input=%q", len(origRunes), len(maskedRunes), text)
		}
		if res.MaskedSpans < 0 {
			t.Fatalf("negative MaskedSpans=%d", res.MaskedSpans)
		}
		anyMasked := false
		for _, h := range res.Hits {
			if h.Masked {
				anyMasked = true
			}
			for _, sn := range h.Snippets {
				snLen := utf8.RuneCountInString(sn.Text)
				if sn.Start < 0 || sn.End <= sn.Start || sn.End > snLen {
					t.Fatalf("invalid snippet [%d,%d) for len=%d", sn.Start, sn.End, snLen)
				}
			}
		}
		if anyMasked != (res.MaskedSpans > 0) {
			t.Fatalf("anyMasked=%v inconsistent with MaskedSpans=%d", anyMasked, res.MaskedSpans)
		}
		for i := range origRunes {
			if maskedRunes[i] != origRunes[i] && maskedRunes[i] != '*' {
				t.Fatalf("rune[%d] changed from %q to non-star %q", i, origRunes[i], maskedRunes[i])
			}
		}
	})
}
