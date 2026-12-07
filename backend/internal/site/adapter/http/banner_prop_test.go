package http_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/platform/http/res"
	sitetest "myblogx/internal/site/apptest"
	"myblogx/internal/testkit/proptest"
)

// TestBannerLegacyCropIgnoredAndNeverLeaksProperty verifies BUG-096 (historical
// crop-preservation bug, followed by #203 crop retirement): arbitrary legacy crop
// JSON objects on POST/PUT are accepted without error, never leak a "crop" key in
// any response JSON, and all supported banner fields update accurately.
func TestBannerLegacyCropIgnoredAndNeverLeaksProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		env := sitetest.NewEnv(conf.Site{}, conf.AI{}, "test", "")
		env.Images.Put(11, "/a.png")
		env.Images.Put(12, "/b.png")
		r := newBannerEngine(env)

		initTitle := strings.TrimSpace(rapid.SampledFrom([]string{"", "首页横幅", "<b>Hello</b>", "  trim  "}).Draw(rt, "initTitle"))
		initHref := rapid.SampledFrom([]string{"", "/a", "https://example.com/1"}).Draw(rt, "initHref")
		initShow := rapid.Bool().Draw(rt, "initShow")

		createPayload, _ := json.Marshal(map[string]any{
			"cover_image_id": "11",
			"title":          initTitle,
			"href":           initHref,
			"show":           initShow,
		})
		created := doJSON(t, r, "POST", "/api/banners", string(createPayload))
		if created.Code != res.SuccessCode {
			rt.Fatalf("create failed: code=%d msg=%s", created.Code, created.Msg)
		}
		assertNoCropKey(t, "create", created.Data)
		idObj := decodeData[struct {
			ID string `json:"id"`
		}](t, created.Data)

		// Update with or without arbitrary legacy crop object.
		nextCover := rapid.SampledFrom([]string{"11", "12"}).Draw(rt, "nextCover")
		nextTitle := rapid.SampledFrom([]string{"", "新标题", "  带空格  ", "Title-2"}).Draw(rt, "nextTitle")
		nextHref := rapid.SampledFrom([]string{"/x", "/y", ""}).Draw(rt, "nextHref")
		nextShow := rapid.Bool().Draw(rt, "nextShow")
		updateMap := map[string]any{
			"cover_image_id": nextCover,
			"title":          nextTitle,
			"href":           nextHref,
			"show":           nextShow,
		}
		if rapid.Bool().Draw(rt, "includeCrop") {
			updateMap["crop"] = map[string]any{
				"focus_x": rapid.Float64Range(-10, 10).Draw(rt, "fx"),
				"focus_y": rapid.Float64Range(-10, 10).Draw(rt, "fy"),
				"zoom":    rapid.Float64Range(0, 20).Draw(rt, "zoom"),
			}
		}
		updatePayload, _ := json.Marshal(updateMap)
		updated := doJSON(t, r, "PUT", "/api/banners/"+idObj.ID, string(updatePayload))
		if updated.Code != res.SuccessCode {
			rt.Fatalf("update failed: code=%d msg=%s", updated.Code, updated.Msg)
		}
		assertNoCropKey(t, "update", updated.Data)

		listed := doJSON(t, r, "GET", "/api/banners?limit=20", "")
		if listed.Code != res.SuccessCode {
			rt.Fatalf("list failed: code=%d msg=%s", listed.Code, listed.Msg)
		}
		assertNoCropKey(t, "list", listed.Data)
		items := decodeData[struct {
			List []struct {
				ID           string `json:"id"`
				CoverImageID string `json:"cover_image_id"`
				Title        string `json:"title"`
				Href         string `json:"href"`
				Show         bool   `json:"show"`
			} `json:"list"`
		}](t, listed.Data)
		if len(items.List) != 1 {
			rt.Fatalf("expected 1 banner, got %d", len(items.List))
		}
		got := items.List[0]
		if got.CoverImageID != nextCover || got.Title != strings.TrimSpace(nextTitle) || got.Href != nextHref || got.Show != nextShow {
			rt.Fatalf("banner update mismatch: got=%+v want cover=%s title=%q href=%q show=%v",
				got, nextCover, strings.TrimSpace(nextTitle), nextHref, nextShow)
		}
	})
}

// TestBannerTriStateShowFilterProperty verifies BUG-097:
// over arbitrary mixtures of shown and hidden banners, the three query states
// (omitted, show=true, show=false) form an exact partition:
//   - show=true returns only Show==true items
//   - show=false returns only Show==false items
//   - omitted returns the disjoint union of both
func TestBannerTriStateShowFilterProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		env := sitetest.NewEnv(conf.Site{}, conf.AI{}, "test", "")
		env.Images.Put(11, "/a.png")
		r := newBannerEngine(env)

		flags := rapid.SliceOfN(rapid.Bool(), 0, 15).Draw(rt, "flags")
		wantShown, wantHidden := 0, 0
		for i, show := range flags {
			if show {
				wantShown++
			} else {
				wantHidden++
			}
			body := fmt.Sprintf(`{"cover_image_id":"11","title":"b-%d","href":"/%d","show":%t}`, i, i, show)
			resp := doJSON(t, r, "POST", "/api/banners", body)
			if resp.Code != res.SuccessCode {
				rt.Fatalf("seed banner %d failed: %s", i, resp.Msg)
			}
		}

		type listPayload struct {
			List []struct {
				ID   string `json:"id"`
				Show bool   `json:"show"`
			} `json:"list"`
		}

		allResp := decodeData[listPayload](t, doJSON(t, r, "GET", "/api/banners?limit=50", "").Data)
		shownResp := decodeData[listPayload](t, doJSON(t, r, "GET", "/api/banners?limit=50&show=true", "").Data)
		hiddenResp := decodeData[listPayload](t, doJSON(t, r, "GET", "/api/banners?limit=50&show=false", "").Data)

		if len(shownResp.List) != wantShown {
			rt.Fatalf("show=true len=%d want=%d", len(shownResp.List), wantShown)
		}
		if len(hiddenResp.List) != wantHidden {
			rt.Fatalf("show=false len=%d want=%d", len(hiddenResp.List), wantHidden)
		}
		if len(allResp.List) != wantShown+wantHidden {
			rt.Fatalf("omitted show len=%d want=%d", len(allResp.List), wantShown+wantHidden)
		}
		for _, item := range shownResp.List {
			if !item.Show {
				rt.Fatalf("show=true leaked hidden item %+v", item)
			}
		}
		for _, item := range hiddenResp.List {
			if item.Show {
				rt.Fatalf("show=false leaked shown item %+v", item)
			}
		}
	})
}
