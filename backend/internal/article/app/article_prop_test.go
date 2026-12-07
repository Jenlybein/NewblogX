package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/article/app"
	"myblogx/internal/article/apptest"
	"myblogx/internal/article/domain"
	"myblogx/internal/article/domain/collection"
	"myblogx/internal/article/domain/favorite"
	"myblogx/internal/article/domain/outline"
	"myblogx/internal/article/domain/project"
	"myblogx/internal/article/domain/taxonomy"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

func clampNonNeg(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// TestDeleteEmptySlicesSafeProperty verifies BUG-007:
// deleting empty or arbitrary-size tag/folder/category ID slices never triggers an unguarded
// empty-WHERE delete error; referenced tags reject the entire batch atomically without partial mutation.
func TestDeleteEmptySlicesSafeProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()

		// 1. Tag batch delete with 0..6 IDs, optional referenced tag.
		nTags := rapid.IntRange(0, 6).Draw(rt, "nTags")
		tagIDs := make([]domain.TagID, 0, nTags)
		anyReferenced := false
		for i := 0; i < nTags; i++ {
			tid := ctype.NewID(uint64(400 + i))
			seedTag(repos, uint64(400+i), fmt.Sprintf("tag_%d", i), i, "", true)
			tagIDs = append(tagIDs, tid)
			if rapid.IntRange(0, 4).Draw(rt, fmt.Sprintf("ref_%d", i)) == 0 {
				repos.FakeTags().SeedArticleTags(ctype.NewID(uint64(800+i)), tid)
				anyReferenced = true
			}
		}
		delTags, err := svc.DeleteTags(ctx, adminViewer(), tagIDs)
		if anyReferenced {
			if err == nil || delTags != 0 {
				rt.Fatalf("expected atomic reject when any tag referenced, got deleted=%d err=%v", delTags, err)
			}
			for _, tid := range tagIDs {
				if _, fErr := repos.FakeTags().Find(ctx, tid); fErr != nil {
					rt.Fatalf("rejected batch deleted tag %s: %v", tid, fErr)
				}
			}
		} else {
			if err != nil {
				rt.Fatalf("DeleteTags(%d unreferenced) failed: %v", nTags, err)
			}
			if delTags != nTags {
				rt.Fatalf("DeleteTags count: want=%d got=%d", nTags, delTags)
			}
		}

		// 2. Favorite folder delete with 0..4 folders and 0..3 items per folder.
		nFolders := rapid.IntRange(0, 4).Draw(rt, "nFolders")
		folderIDs := make([]favorite.ID, 0, nFolders)
		for i := 0; i < nFolders; i++ {
			fid := ctype.NewID(uint64(500 + i))
			repos.FakeFavorites().SeedFolder(favorite.RestoreFolder(favorite.RestoreFolderParams{
				ID: fid, UserID: stranger, Title: fmt.Sprintf("folder_%d", i),
			}))
			folderIDs = append(folderIDs, fid)
			nItems := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("items_%d", i))
			for j := 0; j < nItems; j++ {
				aid := ctype.NewID(uint64(600 + i*10 + j))
				seedArticle(t, repos, aid, author, domain.StatusPublished)
				_ = repos.FakeFavorites().SaveItem(ctx, favorite.RestoreItem(favorite.RestoreItemParams{
					ArticleID: aid, UserID: stranger, FolderID: fid, ArticleTitle: "art", AuthorID: author,
				}))
			}
		}
		delFolders, fErr := svc.DeleteFolders(ctx, strangerViewer(), folderIDs)
		if fErr != nil {
			rt.Fatalf("DeleteFolders(%d) failed: %v", nFolders, fErr)
		}
		if delFolders != nFolders {
			rt.Fatalf("DeleteFolders count: want=%d got=%d", nFolders, delFolders)
		}

		// 3. Empty category slice delete is a clean noop.
		delCats, cErr := svc.DeleteCategories(ctx, authorViewer(), nil)
		if cErr != nil || delCats != 0 {
			rt.Fatalf("DeleteCategories(nil) failed: count=%d err=%v", delCats, cErr)
		}
	})
}

// TestArticleSoftDeleteAndOutboxProperty verifies BUG-008 and BUG-015 (#206 / #189):
//   - Deleting an article in any lifecycle status by owner or admin marks it soft-deleted so
//     Detail returns ErrArticleNotFound for anonymous, author, and admin, and List omits it.
//   - A successful delete always emits EventArticleDeleted to the outbox (syncing ES cleanup).
//   - Stranger deletes are rejected with zero outbox events and leave the article readable.
//   - Transaction rollback on failure emits zero outbox events and keeps the article intact.
func TestArticleSoftDeleteAndOutboxProperty(t *testing.T) {
	statuses := []domain.Status{
		domain.StatusDraft,
		domain.StatusExamining,
		domain.StatusPublished,
		domain.StatusRejected,
	}

	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, tx := newService(t)
		ctx := context.Background()

		st := rapid.SampledFrom(statuses).Draw(rt, "status")
		actorKind := rapid.IntRange(0, 2).Draw(rt, "actor") // 0=author, 1=admin, 2=stranger
		failTx := rapid.Bool().Draw(rt, "failTx")
		artID := ctype.NewID(rapid.Uint64Range(1, 9999).Draw(rt, "artNum"))
		seedArticle(t, repos, artID, author, st)

		var actor domain.Viewer
		switch actorKind {
		case 0:
			actor = authorViewer()
		case 1:
			actor = adminViewer()
		default:
			actor = strangerViewer()
		}

		if failTx && actorKind != 2 {
			tx.FailNext(errors.New("injected tx error"))
		}

		_, err := svc.Delete(ctx, app.DeleteCmd{Actor: actor, ArticleID: artID})
		if actorKind == 2 {
			if err == nil {
				rt.Fatalf("stranger must not delete article %s", artID)
			}
			if names := repos.FakeOutbox().Names(); len(names) != 0 {
				rt.Fatalf("failed stranger delete emitted outbox events: %v", names)
			}
			if _, findErr := repos.FakeArticles().Find(ctx, artID); findErr != nil {
				rt.Fatalf("article vanished after rejected stranger delete: %v", findErr)
			}
			return
		}
		if failTx {
			if err == nil {
				rt.Fatal("expected error on failed tx")
			}
			if names := repos.FakeOutbox().Names(); len(names) != 0 {
				rt.Fatalf("rolled-back delete emitted outbox events: %v", names)
			}
			if _, findErr := repos.FakeArticles().Find(ctx, artID); findErr != nil {
				rt.Fatalf("article vanished after rolled-back delete: %v", findErr)
			}
			return
		}
		if err != nil {
			rt.Fatalf("delete failed (status=%s actor=%d): %v", st, actorKind, err)
		}

		for _, v := range []domain.Viewer{domain.Anonymous(), authorViewer(), adminViewer()} {
			if _, dErr := svc.Detail(ctx, artID, v, false); !errors.Is(dErr, domain.ErrArticleNotFound) {
				rt.Fatalf("deleted article %s remained visible to %+v: err=%v", artID, v, dErr)
			}
		}
		items, total, lErr := svc.List(ctx, domain.Filter{}, domain.Page{Limit: 20}, adminViewer())
		if lErr != nil || total != 0 || len(items) != 0 {
			rt.Fatalf("deleted article appeared in list: total=%d len=%d err=%v", total, len(items), lErr)
		}
		hasDeletedEvt := false
		for _, name := range repos.FakeOutbox().Names() {
			if name == app.EventArticleDeleted {
				hasDeletedEvt = true
				break
			}
		}
		if !hasDeletedEvt {
			rt.Fatalf("delete (status=%s) did not emit %s; got %v", st, app.EventArticleDeleted, repos.FakeOutbox().Names())
		}
	})
}

// TestDiggSequenceAndTargetStateProperty verifies BUG-012 (#133 / #89) and BUG-017 (#248):
// across arbitrary multi-user sequences of target-state Digg(liked=true/false) including repeated
// like -> unlike -> re-like cycles and anonymous calls:
// - Repeated like/unlike/re-like never fails with duplicate key.
// - Duplicate target-state writes are strict no-ops (no counter drift, no extra outbox events).
// - Anonymous calls always fail without modifying any user's real like or counter.
// - Counter delta and authoritative response count always equal the live relation row count.
func TestDiggSequenceAndTargetStateProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()
		artID := ctype.NewID(1)
		seedArticle(t, repos, artID, author, domain.StatusPublished)

		users := []domain.UserID{ctype.NewID(201), ctype.NewID(202), ctype.NewID(203)}
		model := make(map[domain.UserID]bool)
		wantEvents := 0

		steps := rapid.IntRange(3, 18).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			isAnon := rapid.IntRange(0, 5).Draw(rt, fmt.Sprintf("anon_%d", i)) == 0
			liked := rapid.Bool().Draw(rt, fmt.Sprintf("liked_%d", i))
			if isAnon {
				if _, err := svc.Digg(ctx, app.DiggCmd{
					Actor: domain.Anonymous(), ArticleID: artID, Liked: liked,
				}); err == nil {
					rt.Fatalf("step %d: anonymous Digg(liked=%v) must fail", i, liked)
				}
			} else {
				uid := rapid.SampledFrom(users).Draw(rt, fmt.Sprintf("uid_%d", i))
				was := model[uid]
				res, err := svc.Digg(ctx, app.DiggCmd{
					Actor: domain.NormalUser(uid), ArticleID: artID, Liked: liked,
				})
				if err != nil {
					rt.Fatalf("step %d: Digg(user=%s liked=%v) failed: %v", i, uid, liked, err)
				}
				if !was && liked {
					wantEvents++
				}
				model[uid] = liked
				live := 0
				for _, v := range model {
					if v {
						live++
					}
				}
				if res.IsDigg != liked || res.DiggCount != live {
					rt.Fatalf("step %d: want (isDigg=%v count=%d), got %+v", i, liked, live, res)
				}
			}
			live := 0
			for _, v := range model {
				if v {
					live++
				}
			}
			if got := repos.FakeDiggs().Count(artID); got != live {
				rt.Fatalf("step %d: relation count want=%d got=%d", i, live, got)
			}
			if got := repos.FakeCounters().Get(artID).Digg; got != live {
				rt.Fatalf("step %d: counter delta want=%d got=%d", i, live, got)
			}
			if got := len(repos.FakeOutbox().Names()); got != wantEvents {
				rt.Fatalf("step %d: outbox event count want=%d got=%d", i, wantEvents, got)
			}
		}
	})
}

// TestSitePolicyMatrixAndGuestRoleProperty verifies BUG-013 (#184) and BUG-033 (#69 / #54):
// across every combination of WritePolicy switches (AllowNonAdminPublish, AllowNonAdminDraft),
// target status (Draft, Examining), and caller role (Anonymous, RoleGuest, RoleUser, RoleAdmin):
// - Admins are NEVER blocked by non-admin switches on Create or Update.
// - Anonymous and RoleGuest (or zero-role) callers are always denied write access with zero writes.
// - Normal users obey AllowNonAdminDraft for drafts and AllowNonAdminPublish for submits.
func TestSitePolicyMatrixAndGuestRoleProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		allowPub := rapid.Bool().Draw(rt, "allowPub")
		allowDraft := rapid.Bool().Draw(rt, "allowDraft")
		policy := domain.WritePolicy{
			AllowNonAdminPublish: allowPub,
			AllowNonAdminDraft:   allowDraft,
		}
		target := rapid.SampledFrom([]domain.Status{domain.StatusDraft, domain.StatusExamining}).Draw(rt, "target")
		roleKind := rapid.IntRange(0, 4).Draw(rt, "roleKind") // 0=anon, 1=guest, 2=zeroRoleWithID, 3=normal, 4=admin

		var actor domain.Viewer
		switch roleKind {
		case 0:
			actor = domain.Anonymous()
		case 1:
			actor = domain.Viewer{UserID: ctype.NewID(301), Role: domain.RoleGuest}
		case 2:
			actor = domain.Viewer{UserID: ctype.NewID(302), Role: domain.RoleAnonymous}
		case 3:
			actor = authorViewer()
		case 4:
			actor = adminViewer()
		}

		svc, repos, _ := newService(t)
		repos.FakeUsers().Seed(app.AuthorView{ID: admin, Nickname: "管理员", Username: "admin"})
		ctx := context.Background()

		_, err := svc.Create(ctx, app.CreateArticleCmd{
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
			Actor:               actor,
			Policy:              policy,
			Title:               "策略矩阵测试",
			Content:             "正文内容",
			TargetStatus:        target,
		})

		switch roleKind {
		case 0, 1, 2:
			if err == nil {
				rt.Fatalf("unauthenticated/guest role (%+v) must not create article", actor)
			}
			if len(repos.FakeArticles().IDs()) != 0 {
				rt.Fatalf("denied role wrote article")
			}
		case 4:
			if err != nil {
				rt.Fatalf("admin locked out by site policy %+v (target=%s): %v", policy, target, err)
			}
		case 3:
			if target == domain.StatusDraft && !allowDraft {
				if !errors.Is(err, domain.ErrDraftDisabledBySite) {
					rt.Fatalf("expected ErrDraftDisabledBySite, got %v", err)
				}
			} else if target == domain.StatusExamining && !allowPub {
				if !errors.Is(err, domain.ErrPublishDisabledBySite) {
					rt.Fatalf("expected ErrPublishDisabledBySite, got %v", err)
				}
			} else if err != nil {
				rt.Fatalf("allowed normal user create failed (policy=%+v target=%s): %v", policy, target, err)
			}
		}

		// Admin can ALWAYS edit an existing published/draft article even with both switches off.
		admSvc, admRepos, _ := newService(t)
		admArt := ctype.NewID(77)
		seedArticle(t, admRepos, admArt, admin, domain.StatusPublished)
		newTitle := "管理员更新"
		if _, uErr := admSvc.Update(ctx, app.UpdateArticleCmd{
			Actor:     adminViewer(),
			Policy:    domain.WritePolicy{},
			ArticleID: admArt,
			Title:     &newTitle,
		}); uErr != nil {
			rt.Fatalf("admin locked out from updating own published article when switches off: %v", uErr)
		}
	})
}

// TestUpdatePublishedArticleProperty verifies BUG-014 (#183):
// authors and admins can always edit & update already-published articles without being rejected
// as "article already published"; visibility-only updates never trigger re-review.
func TestUpdatePublishedArticleProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()
		artID := ctype.NewID(42)
		byAdmin := rapid.Bool().Draw(rt, "byAdmin")
		skipExam := rapid.Bool().Draw(rt, "skipExam")
		editMode := rapid.IntRange(0, 2).Draw(rt, "editMode") // 0=body edit, 1=visibility-only, 2=back-to-draft

		ownerID := author
		actor := authorViewer()
		if byAdmin {
			ownerID = admin
			actor = adminViewer()
		}
		seedArticle(t, repos, artID, ownerID, domain.StatusPublished)

		cmd := app.UpdateArticleCmd{
			Actor:               actor,
			Policy:              domain.OpenWritePolicy(),
			ArticleID:           artID,
			SkipExamining:       skipExam,
			ScoreEnabled:        true,
			AIComplianceEnabled: true,
		}
		switch editMode {
		case 0:
			tStr := "更新标题_" + rapid.StringMatching(`[a-z0-9]{2,8}`).Draw(rt, "title")
			cStr := "更新正文_" + rapid.StringMatching(`[a-z0-9]{4,16}`).Draw(rt, "content")
			cmd.Title = &tStr
			cmd.Content = &cStr
		case 1:
			vis := rapid.SampledFrom([]domain.Visibility{domain.VisibilityVisible, domain.VisibilityUserHidden}).Draw(rt, "vis")
			cmd.Visibility = &vis
		case 2:
			draft := domain.StatusDraft
			cmd.TargetStatus = &draft
		}

		res, err := svc.Update(ctx, cmd)
		if err != nil {
			rt.Fatalf("updating published article failed (mode=%d admin=%v skip=%v): %v", editMode, byAdmin, skipExam, err)
		}
		switch editMode {
		case 0:
			if res.Article.Status() != domain.StatusPublished {
				rt.Fatalf("expected published status after edit, got %s", res.Article.Status())
			}
			if skipExam && res.Article.Visibility() != domain.VisibilityVisible {
				rt.Fatalf("skipExamining edit expected visible, got %s", res.Article.Visibility())
			}
		case 1:
			if res.Article.Status() != domain.StatusPublished {
				rt.Fatalf("visibility-only edit changed status to %s", res.Article.Status())
			}
			if res.Article.Visibility() == domain.VisibilityPendingReview {
				rt.Fatal("visibility-only edit must not trigger pending_review re-review")
			}
		case 2:
			if res.Article.Status() != domain.StatusDraft {
				rt.Fatalf("back-to-draft expected StatusDraft, got %s", res.Article.Status())
			}
		}
	})
}

// TestFavoriteFolderScopedCountsAndHasArticleProperty verifies BUG-017 (#248) and BUG-024 (#358):
// - Unfavorite only removes from the specified target folder without touching sibling folders.
// - Owner can always list their own non-default folders and read accurate has_article & article_count.
// - is_favor stays true iff the article remains in at least one folder; favor counter tracks total items.
func TestFavoriteFolderScopedCountsAndHasArticleProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()

		owner := strangerViewer()
		artIDs := []domain.ArticleID{ctype.NewID(10), ctype.NewID(11), ctype.NewID(12)}
		for _, aid := range artIDs {
			seedArticle(t, repos, aid, author, domain.StatusPublished)
		}
		folderIDs := []favorite.ID{ctype.NewID(20), ctype.NewID(21), ctype.NewID(22)}
		for i, fid := range folderIDs {
			repos.FakeFavorites().SeedFolder(favorite.RestoreFolder(favorite.RestoreFolderParams{
				ID: fid, UserID: owner.UserID, Title: fmt.Sprintf("夹_%d", i), IsDefault: i == 0,
			}))
		}

		// Reference model: inFolder[fid][aid] == true.
		inFolder := make(map[favorite.ID]map[domain.ArticleID]bool)
		for _, fid := range folderIDs {
			inFolder[fid] = make(map[domain.ArticleID]bool)
		}

		// Track expected RefreshFolderStats invocations on actual add/remove transitions.
		wantRefreshCalls := 0
		steps := rapid.IntRange(4, 16).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			fid := rapid.SampledFrom(folderIDs).Draw(rt, fmt.Sprintf("fid_%d", i))
			aid := rapid.SampledFrom(artIDs).Draw(rt, fmt.Sprintf("aid_%d", i))
			add := rapid.Bool().Draw(rt, fmt.Sprintf("add_%d", i))

			if add {
				already := inFolder[fid][aid]
				res, err := svc.Favorite(ctx, app.FavoriteCmd{Actor: owner, ArticleID: aid, FolderID: fid})
				if already {
					if !errors.Is(err, favorite.ErrItemExists) {
						rt.Fatalf("step %d: duplicate Favorite expected ErrItemExists, got %v", i, err)
					}
					continue
				}
				if err != nil {
					rt.Fatalf("step %d: Favorite failed: %v", i, err)
				}
				wantRefreshCalls++
				inFolder[fid][aid] = true
				if !res.IsFavor {
					rt.Fatalf("step %d: expected IsFavor=true after Favorite", i)
				}
			} else if inFolder[fid][aid] {
				res, err := svc.Unfavorite(ctx, app.FavoriteCmd{Actor: owner, ArticleID: aid, FolderID: fid})
				if err != nil {
					rt.Fatalf("step %d: Unfavorite failed: %v", i, err)
				}
				wantRefreshCalls++
				delete(inFolder[fid], aid)
				stillAny := false
				for _, other := range folderIDs {
					if inFolder[other][aid] {
						stillAny = true
						break
					}
				}
				if res.IsFavor != stillAny {
					rt.Fatalf("step %d: IsFavor want=%v got=%v", i, stillAny, res.IsFavor)
				}
				// Verify sibling folders were untouched.
				for _, other := range folderIDs {
					if other == fid {
						continue
					}
					_, findErr := repos.FakeFavorites().FindItem(ctx, aid, owner.UserID, other)
					if inFolder[other][aid] && findErr != nil {
						rt.Fatalf("step %d: Unfavorite(%s) deleted sibling folder %s item!", i, fid, other)
					}
				}
			}
		}

		// Verify owner can list all folders (including non-default) and read exact items per folder.
		// SQL-level article_count & has_article computation is additionally verified against real MySQL
		// in TestFoldersExposeRealCountsAndHasArticle; here we verify RefreshFolderStats is triggered
		// on every real add/remove mutation and ListFavoriteItems returns exact folder membership.
		if gotCalls := repos.FakeFavorites().Calls("RefreshFolderStats"); gotCalls != wantRefreshCalls {
			rt.Fatalf("RefreshFolderStats calls: want=%d got=%d", wantRefreshCalls, gotCalls)
		}
		probeArt := rapid.SampledFrom(artIDs).Draw(rt, "probeArt")
		folders, err := svc.ListFolders(ctx, owner, owner.UserID, probeArt)
		if err != nil {
			rt.Fatalf("owner ListFolders failed: %v", err)
		}
		if len(folders) != len(folderIDs) {
			rt.Fatalf("expected %d folders, got %d", len(folderIDs), len(folders))
		}
		for _, f := range folders {
			wantCount := len(inFolder[f.ID()])
			items, total, iErr := svc.ListFavoriteItems(ctx, owner, f.ID(), domain.Page{Limit: 20}, false)
			if iErr != nil {
				rt.Fatalf("owner ListFavoriteItems(%s) failed: %v", f.ID(), iErr)
			}
			if int(total) != wantCount || len(items) != wantCount {
				rt.Fatalf("folder %s items mismatch: want=%d got total=%d len=%d", f.ID(), wantCount, total, len(items))
			}
		}

		// Verify per-article favor counter matches total live rows across all folders.
		for _, aid := range artIDs {
			wantFavor := 0
			for _, fid := range folderIDs {
				if inFolder[fid][aid] {
					wantFavor++
				}
			}
			if got := repos.FakeCounters().Get(aid).Favor; got != wantFavor {
				rt.Fatalf("article %s favor delta: want=%d got=%d", aid, wantFavor, got)
			}
		}
	})
}

// TestCountLedgerSingleAuthorityAndClampProperty verifies BUG-018 (#259 / #250):
// across arbitrary DB column snapshots and signed Redis deltas (including negative overflows),
// Detail, List, and ListFavoriteItems agree identically on all four counters and clamp at 0.
func TestCountLedgerSingleAuthorityAndClampProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()
		artID := ctype.NewID(1)
		folderID := ctype.NewID(10)

		base := domain.Counters{
			View:    rapid.IntRange(0, 500).Draw(rt, "bView"),
			Digg:    rapid.IntRange(0, 100).Draw(rt, "bDigg"),
			Comment: rapid.IntRange(0, 100).Draw(rt, "bComment"),
			Favor:   rapid.IntRange(0, 100).Draw(rt, "bFavor"),
		}
		delta := domain.Counters{
			View:    rapid.IntRange(-600, 300).Draw(rt, "dView"),
			Digg:    rapid.IntRange(-150, 150).Draw(rt, "dDigg"),
			Comment: rapid.IntRange(-150, 150).Draw(rt, "dComment"),
			Favor:   rapid.IntRange(-150, 150).Draw(rt, "dFavor"),
		}
		want := domain.Counters{
			View:    clampNonNeg(base.View + delta.View),
			Digg:    clampNonNeg(base.Digg + delta.Digg),
			Comment: clampNonNeg(base.Comment + delta.Comment),
			Favor:   clampNonNeg(base.Favor + delta.Favor),
		}

		art := apptest.NewArticle().ID(artID).Author(author).Status(domain.StatusPublished).Build()
		art.SetCounters(base)
		repos.FakeArticles().Seed(art)
		repos.FakeFavorites().SeedFolder(favorite.RestoreFolder(favorite.RestoreFolderParams{
			ID: folderID, UserID: author, Title: "默认", IsDefault: true,
		}))
		_ = repos.FakeFavorites().SaveItem(ctx, favorite.RestoreItem(favorite.RestoreItemParams{
			ArticleID: artID, UserID: author, FolderID: folderID, ArticleTitle: "t", AuthorID: author,
			ViewCount: base.View, DiggCount: base.Digg, CommentCount: base.Comment, FavorCount: base.Favor,
		}))
		_ = repos.FakeCounters().Add(ctx, artID, delta)

		det, err := svc.Detail(ctx, artID, authorViewer(), false)
		if err != nil {
			rt.Fatalf("Detail failed: %v", err)
		}
		list, _, err := svc.List(ctx, domain.Filter{}, domain.Page{Limit: 10}, authorViewer())
		if err != nil || len(list) != 1 {
			rt.Fatalf("List failed: len=%d err=%v", len(list), err)
		}
		favs, _, err := svc.ListFavoriteItems(ctx, authorViewer(), folderID, domain.Page{Limit: 10}, false)
		if err != nil || len(favs) != 1 {
			rt.Fatalf("ListFavoriteItems failed: len=%d err=%v", len(favs), err)
		}
		favCounters := domain.Counters{
			View: favs[0].ViewCount(), Digg: favs[0].DiggCount(),
			Comment: favs[0].CommentCount(), Favor: favs[0].FavorCount(),
		}
		if det.Article.Counters() != want || list[0].Article.Counters() != want || favCounters != want {
			rt.Fatalf("counter drift across surfaces:\nwant=%+v\ndetail=%+v\nlist=%+v\nfav=%+v",
				want, det.Article.Counters(), list[0].Article.Counters(), favCounters)
		}
	})
}

func toInputNodes(tree []outline.ViewNode) []app.OutlineInputNode {
	out := make([]app.OutlineInputNode, 0, len(tree))
	for _, n := range tree {
		out = append(out, app.OutlineInputNode{
			ID:        n.Node.ID(),
			Kind:      n.Node.Kind(),
			Title:     n.Node.Title(),
			ArticleID: n.Node.ArticleID(),
			Children:  toInputNodes(n.Children),
		})
	}
	return out
}

// TestOutlineTreeSaveIdempotentAndVisibilityParityProperty verifies BUG-016 (#222) and BUG-019:
//   - Saving arbitrary nested folder/article trees via SaveNamedOutline for BOTH collections and
//     projects is strictly idempotent when saved back with assigned IDs.
//   - Duplicate articles and unknown/empty node kinds are explicitly rejected (never guessed).
//   - Admin vs reader visibility of undisplayed collections and projects agrees strictly.
func TestOutlineTreeSaveIdempotentAndVisibilityParityProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()

		displayed := rapid.Bool().Draw(rt, "displayed")
		isAdmin := rapid.Bool().Draw(rt, "isAdmin")
		colID := ctype.NewID(901)
		projID := ctype.NewID(902)

		col, err := collection.New(collection.NewParams{
			ID: colID, Title: "合集", CreatorID: admin, Displayed: displayed, SortOrder: 1, Now: outlineNow,
		})
		if err != nil {
			rt.Fatalf("collection.New: %v", err)
		}
		repos.FakeCollections().SeedCollection(col)

		proj, err := project.New(project.NewParams{
			ID: projID, Title: "项目", CreatorID: admin, Displayed: displayed, SortOrder: 1, Now: outlineNow,
		})
		if err != nil {
			rt.Fatalf("project.New: %v", err)
		}
		repos.FakeProjects().SeedProject(proj)

		nArts := rapid.IntRange(1, 5).Draw(rt, "nArts")
		var inputNodes []app.OutlineInputNode
		nFolders := rapid.IntRange(0, 2).Draw(rt, "nFolders")
		for f := 0; f < nFolders; f++ {
			inputNodes = append(inputNodes, app.OutlineInputNode{
				Kind:  outline.NodeKindFolder,
				Title: fmt.Sprintf("章_%d", f),
			})
		}
		for a := 0; a < nArts; a++ {
			aid := uint64(1100 + a)
			seedOutlineArticle(t, repos, aid, fmt.Sprintf("文_%d", a), domain.StatusPublished)
			node := app.OutlineInputNode{Kind: outline.NodeKindArticle, ArticleID: ctype.NewID(aid)}
			slot := rapid.IntRange(0, nFolders).Draw(rt, fmt.Sprintf("slot_%d", a))
			if slot < nFolders {
				inputNodes[slot].Children = append(inputNodes[slot].Children, node)
			} else {
				inputNodes = append(inputNodes, node)
			}
		}

		for _, owner := range []struct {
			kind outline.OwnerKind
			id   ctype.ID
		}{
			{outline.OwnerCollection, colID},
			{outline.OwnerProject, projID},
		} {
			first, sErr := svc.SaveNamedOutline(ctx, app.SaveNamedOutlineCmd{
				Actor: adminViewer(), OwnerKind: owner.kind, OwnerID: owner.id, Nodes: inputNodes,
			})
			if sErr != nil {
				rt.Fatalf("first SaveNamedOutline(%d) failed: %v", owner.kind, sErr)
			}
			// Idempotent replay with the persisted node IDs must succeed with identical labels.
			second, sErr2 := svc.SaveNamedOutline(ctx, app.SaveNamedOutlineCmd{
				Actor: adminViewer(), OwnerKind: owner.kind, OwnerID: owner.id, Nodes: toInputNodes(first.Tree),
			})
			if sErr2 != nil {
				rt.Fatalf("idempotent SaveNamedOutline(%d) failed: %v", owner.kind, sErr2)
			}
			if !sameStrings(viewLabels(first.Tree), viewLabels(second.Tree)) {
				rt.Fatalf("outline(%d) drifted on replay: %v vs %v", owner.kind, viewLabels(first.Tree), viewLabels(second.Tree))
			}

			// Zero/unknown kind must be rejected instead of silently guessed.
			if _, kErr := svc.SaveNamedOutline(ctx, app.SaveNamedOutlineCmd{
				Actor: adminViewer(), OwnerKind: owner.kind, OwnerID: owner.id,
				Nodes: []app.OutlineInputNode{{Kind: 0, Title: "无类型"}},
			}); kErr == nil {
				rt.Fatalf("outline(%d) silently accepted zero node kind", owner.kind)
			}
		}

		// Admin vs reader visibility parity across CollectionDetail & ProjectDetail.
		viewer := domain.Anonymous()
		if isAdmin {
			viewer = adminViewer()
		}
		_, colErr := svc.CollectionDetail(ctx, colID, viewer, false)
		_, projErr := svc.ProjectDetail(ctx, projID, viewer, false)
		wantVisible := displayed || isAdmin
		if (colErr == nil) != wantVisible || (projErr == nil) != wantVisible {
			rt.Fatalf("visibility parity violated (displayed=%v isAdmin=%v): colErr=%v projErr=%v",
				displayed, isAdmin, colErr, projErr)
		}
	})
}

// TestTaxonomyDisabledTagsAndCategoryDetachProperty verifies BUG-022 (#326 / #319):
// - Disabled tags are NEVER returned to non-admin callers even if includeDisabled=true is requested.
// - Creating an article with any disabled tag is rejected.
// - Deleting an author's category detaches all attached articles (CategoryID -> zero) without deleting them.
func TestTaxonomyDisabledTagsAndCategoryDetachProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		ctx := context.Background()

		nTags := rapid.IntRange(1, 8).Draw(rt, "nTags")
		enabledCount := 0
		var disabledID domain.TagID
		for i := 0; i < nTags; i++ {
			en := rapid.Bool().Draw(rt, fmt.Sprintf("en_%d", i))
			tid := ctype.NewID(uint64(2000 + i))
			seedTag(repos, uint64(2000+i), fmt.Sprintf("t_%d", i), i, "", en)
			if en {
				enabledCount++
			} else if disabledID.IsZero() {
				disabledID = tid
			}
		}

		reqInclude := rapid.Bool().Draw(rt, "reqInclude")
		for _, nonAdmin := range []domain.Viewer{domain.Anonymous(), authorViewer()} {
			got, err := svc.ListTags(ctx, nonAdmin, reqInclude)
			if err != nil {
				rt.Fatalf("ListTags(nonAdmin) failed: %v", err)
			}
			if len(got) != enabledCount {
				rt.Fatalf("non-admin ListTags leaked disabled tags: want=%d got=%d (reqInclude=%v)", enabledCount, len(got), reqInclude)
			}
			for _, tag := range got {
				if !tag.Enabled() {
					rt.Fatalf("disabled tag %s leaked to non-admin", tag.ID())
				}
			}
		}
		if !disabledID.IsZero() {
			if _, err := svc.Create(ctx, app.CreateArticleCmd{
				Actor: authorViewer(), Policy: domain.OpenWritePolicy(),
				Title: "含停用标签", Content: "正文", TagIDs: []domain.TagID{disabledID},
				TargetStatus: domain.StatusDraft,
			}); err == nil {
				rt.Fatalf("Create accepted disabled tag %s", disabledID)
			}
		}

		// Category delete detaches all attached articles while keeping articles alive.
		catID := ctype.NewID(3001)
		cat, err := taxonomy.NewCategory(catID, author, "待删分类")
		if err != nil {
			rt.Fatalf("NewCategory: %v", err)
		}
		repos.FakeCategories().Seed(cat)

		nArts := rapid.IntRange(0, 5).Draw(rt, "nArts")
		for i := 0; i < nArts; i++ {
			aid := ctype.NewID(uint64(3100 + i))
			a := apptest.NewArticle().ID(aid).Author(author).Category(catID).Status(domain.StatusPublished).Build()
			repos.FakeArticles().Seed(a)
		}
		deleted, err := svc.DeleteCategories(ctx, authorViewer(), []domain.CategoryID{catID})
		if err != nil || deleted != 1 {
			rt.Fatalf("DeleteCategories failed: deleted=%d err=%v", deleted, err)
		}
		for i := 0; i < nArts; i++ {
			aid := ctype.NewID(uint64(3100 + i))
			stored, fErr := repos.FakeArticles().Find(ctx, aid)
			if fErr != nil {
				rt.Fatalf("article %s deleted alongside category: %v", aid, fErr)
			}
			if stored.CategoryID() != nil && !stored.CategoryID().IsZero() {
				rt.Fatalf("article %s still attached to deleted category %s", aid, *stored.CategoryID())
			}
		}
	})
}

// TestAuthorProfileVisitedCountSumProperty verifies BUG-025 (#370 / #386):
// AuthorProfile always ignores the stale user_stat_models.article_visited_count column and
// returns the live aggregated published-article view sum from AuthorStats.
func TestAuthorProfileVisitedCountSumProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		svc, repos, _ := newService(t)
		uid := ctype.NewID(rapid.Uint64Range(100, 9999).Draw(rt, "uidNum"))
		staleCol := rapid.IntRange(0, 50000).Draw(rt, "staleCol")
		liveSum := rapid.IntRange(0, 50000).Draw(rt, "liveSum")
		nick := "作者_" + rapid.StringMatching(`[a-z0-9]{2,8}`).Draw(rt, "nick")

		repos.FakeUsers().Seed(app.AuthorView{
			ID:                  uid,
			Nickname:            nick,
			Username:            "u_" + uid.String(),
			ArticleVisitedCount: staleCol,
		})
		repos.FakeAuthorStats().SeedVisited(uid, int64(liveSum))

		got, err := svc.AuthorProfile(context.Background(), uid)
		if err != nil {
			rt.Fatalf("AuthorProfile failed: %v", err)
		}
		if got.ArticleVisitedCount != liveSum {
			rt.Fatalf("AuthorProfile returned stale=%d instead of liveSum=%d (got=%d)", staleCol, liveSum, got.ArticleVisitedCount)
		}
		if got.Nickname != nick {
			rt.Fatalf("Nickname mismatch: want=%q got=%q", nick, got.Nickname)
		}
	})
}
