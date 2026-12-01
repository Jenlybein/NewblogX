package app

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"
)

func TestPublicArticleReaderAdapter_EnforcesPublishedAndPublicVisibility(t *testing.T) {
	db := testutil.SetupSQLite(
		t,
		&schema.ArticleRow{},
		&schema.UserRow{},
		&schema.UserStatRow{},
		&schema.CategoryRow{},
		&schema.TagRow{},
		&schema.ArticleTagRow{},
		&schema.ArticleDiggRow{},
		&schema.UserArticleFavorRow{},
	)

	adminAuthorID := ctype.NewID(537000000000000001)
	normalAuthorID := ctype.NewID(537000000000000002)
	for _, user := range []schema.UserRow{
		{BaseRow: schema.BaseRow{ID: adminAuthorID}, Username: "admin_author", Nickname: "站长", Role: enum.RoleAdmin},
		{BaseRow: schema.BaseRow{ID: normalAuthorID}, Username: "reader_author", Nickname: "普通作者", Role: enum.RoleUser},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("写入用户失败: %v", err)
		}
	}

	tagID := ctype.NewID(537000000000000010)
	if err := db.Create(&schema.TagRow{
		BaseRow:   schema.BaseRow{ID: tagID},
		Title:     "Go",
		IsEnabled: true,
	}).Error; err != nil {
		t.Fatalf("写入标签失败: %v", err)
	}

	publicAdminID := ctype.NewID(537000000000000101)
	publicNormalID := ctype.NewID(537000000000000102)
	draftID := ctype.NewID(537000000000000103)
	pendingID := ctype.NewID(537000000000000104)
	hiddenID := ctype.NewID(537000000000000105)
	deletedID := ctype.NewID(537000000000000106)
	missingID := ctype.NewID(537000000000000199)

	deletedAt := gorm.DeletedAt{Time: time.Now(), Valid: true}
	rows := []schema.ArticleRow{
		{
			BaseRow:          schema.BaseRow{ID: publicAdminID},
			Title:            "公开文章（管理员）",
			Abstract:         "公开摘要",
			Content:          "公开正文内容",
			AuthorID:         adminAuthorID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityVisible,
		},
		{
			BaseRow:          schema.BaseRow{ID: publicNormalID},
			Title:            "公开文章（普通作者）",
			Abstract:         "普通作者公开摘要",
			Content:          "普通作者公开正文",
			AuthorID:         normalAuthorID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityVisible,
		},
		{
			BaseRow:          schema.BaseRow{ID: draftID},
			Title:            "草稿文章",
			Content:          "绝不能泄漏的草稿正文",
			AuthorID:         adminAuthorID,
			PublishStatus:    enum.ArticleStatusDraft,
			VisibilityStatus: enum.ArticleVisibilityVisible,
		},
		{
			BaseRow:          schema.BaseRow{ID: pendingID},
			Title:            "待审核文章",
			Content:          "绝不能泄漏的待审正文",
			AuthorID:         adminAuthorID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityPendingReview,
		},
		{
			BaseRow:          schema.BaseRow{ID: hiddenID},
			Title:            "管理员隐藏文章",
			Content:          "绝不能泄漏的隐藏正文",
			AuthorID:         adminAuthorID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityAdminHidden,
		},
		{
			BaseRow:          schema.BaseRow{ID: deletedID, DeletedAt: deletedAt},
			Title:            "已删除文章",
			Content:          "绝不能泄漏的已删正文",
			AuthorID:         adminAuthorID,
			PublishStatus:    enum.ArticleStatusPublished,
			VisibilityStatus: enum.ArticleVisibilityVisible,
		},
	}
	for _, row := range rows {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("写入文章 %s 失败: %v", row.Title, err)
		}
	}
	if err := db.Create(&schema.ArticleTagRow{ArticleID: publicAdminID, TagID: tagID}).Error; err != nil {
		t.Fatalf("写入文章标签关联失败: %v", err)
	}

	infra := &Infra{DB: db, Logger: testutil.Logger()}
	articleSvc := newArticleService(infra)

	onlyAdmin := false
	adapter := &publicArticleReaderAdapter{
		articles:         articleSvc,
		onlyAdminAuthors: func() bool { return onlyAdmin },
	}

	// 1. 已发布且公开可见文章正常读取
	got, err := adapter.ReadPublicArticle(context.Background(), publicAdminID)
	if err != nil {
		t.Fatalf("公开文章读取失败: %v", err)
	}
	if got.Title != "公开文章（管理员）" || got.Abstract != "公开摘要" || got.Content != "公开正文内容" || got.Author != "站长" {
		t.Fatalf("公开文章内容投影异常: %+v", got)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "Go" {
		t.Fatalf("公开文章标签异常: %+v", got.Tags)
	}

	// 2. 草稿 / 待审 / 隐藏 / 已删除 / 不存在 全部严格拒绝
	for name, id := range map[string]ctype.ID{
		"draft":   draftID,
		"pending": pendingID,
		"hidden":  hiddenID,
		"deleted": deletedID,
		"missing": missingID,
	} {
		if _, err := adapter.ReadPublicArticle(context.Background(), id); !apperr.IsCode(err, apperr.CodeAIArticleUnavailable) {
			t.Fatalf("%s 文章应返回 CodeAIArticleUnavailable，实际: %v", name, err)
		}
	}

	// 3. 开启「仅显示管理员文章」开关时，普通作者公开文章也应拒绝
	onlyAdmin = true
	if _, err := adapter.ReadPublicArticle(context.Background(), publicNormalID); !apperr.IsCode(err, apperr.CodeAIArticleUnavailable) {
		t.Fatalf("开启 onlyAdminAuthors 后普通作者文章应被拒绝，实际: %v", err)
	}
	// 管理员公开文章仍可读
	if _, err := adapter.ReadPublicArticle(context.Background(), publicAdminID); err != nil {
		t.Fatalf("开启 onlyAdminAuthors 后管理员公开文章应仍可读，实际: %v", err)
	}
}
