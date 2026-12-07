package mysql_test

import (
	"context"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/image_ref_enum"
	mediamysql "myblogx/internal/media/adapter/mysql"
	"myblogx/internal/media/domain"
	"myblogx/internal/platform/cdc/imageref"

	"gorm.io/gorm"
)

// TestRepoCompareAndUpdateStatus_EnforcesExpectedState 对应 INV-MEDIA-001：
// SQL 条件更新必须带 WHERE id = ? AND status = ?，失配时不覆盖终局 block。
func TestRepoCompareAndUpdateStatus_EnforcesExpectedState(t *testing.T) {
	ctx := context.Background()
	db := newOrphanDB(t)
	repo := mediamysql.New(db)

	id := seedImage(t, db, 10, testPrefix+"/images/20261207/cas", testNow, domain.StatusPending)

	ok, err := repo.CompareAndUpdateStatus(ctx, id, domain.StatusPending, domain.StatusBlocked)
	if err != nil || !ok {
		t.Fatalf("pending -> block CAS 应成功: ok=%v err=%v", ok, err)
	}

	// 陈旧快照仍认为状态是 pending，试图改回 pass 必须返回 false 且不改动库行。
	ok, err = repo.CompareAndUpdateStatus(ctx, id, domain.StatusPending, domain.StatusPass)
	if err != nil {
		t.Fatalf("CAS 失配不应报错: %v", err)
	}
	if ok {
		t.Fatal("终局 block 不应被陈旧 pending -> pass CAS 覆盖")
	}

	got, err := repo.FindByID(ctx, id)
	if err != nil {
		t.Fatalf("重读图片失败: %v", err)
	}
	if got.Status != domain.StatusBlocked {
		t.Fatalf("库中状态应保持 block，实际 %s", got.Status)
	}
}

// TestOrphanStore_BoundarySoftDeleteHardDeletesLedger 钉住已证伪不变量 INV-MEDIA-007 的现状边界：
// DeleteOwnerRefs（imageref.RebuildArticleRefsByRow 在文章软删时调用）硬删账本行后，
// DeletedArticleRefs 与 LiveRefs 同时返回 0，使回收站文章引用保护失效（需另立 ADR 统一口径）。
func TestOrphanStore_BoundarySoftDeleteHardDeletesLedger(t *testing.T) {
	ctx := context.Background()
	db := newOrphanDB(t)
	store := mediamysql.NewOrphanStore(db, func() conf.QiNiu { return conf.QiNiu{Prefix: testPrefix} })

	key := testPrefix + "/images/20261207/trashed-article-img"
	imgID := seedImage(t, db, 20, key, testNow.Add(-20*24*time.Hour), domain.StatusPass)
	articleID := ctype.NewID(2001)

	if err := db.Create(&sourceArticleRow{
		ID:        articleID,
		Cover:     testCDNHost + key,
		DeletedAt: gorm.DeletedAt{Time: testNow, Valid: true},
	}).Error; err != nil {
		t.Fatalf("造软删文章失败: %v", err)
	}
	seedLedgerRef(t, db, 201, imgID, image_ref_enum.RefTypeArticle, image_ref_enum.RefFieldArticleCover, articleID.Uint64(), 0)

	// 软删 CDC 尚未执行前：DeletedArticleRefs 仍能保护。
	before, err := store.DeletedArticleRefs(ctx, []domain.ImageID{imgID})
	if err != nil || before[imgID] != 1 {
		t.Fatalf("CDC 硬删前应有 1 条受保护引用，实际 %v err=%v", before, err)
	}

	// 模拟 imageref.RebuildArticleRefsByRow(snapshot.IsDeleted()==true) 立即硬删账本行。
	if err := imageref.DeleteOwnerRefs(db, image_ref_enum.RefTypeArticle, articleID); err != nil {
		t.Fatalf("DeleteOwnerRefs 失败: %v", err)
	}

	after, err := store.DeletedArticleRefs(ctx, []domain.ImageID{imgID})
	if err != nil {
		t.Fatalf("DeletedArticleRefs 失败: %v", err)
	}
	live, err := store.LiveRefs(ctx, []string{key})
	if err != nil {
		t.Fatalf("LiveRefs 失败: %v", err)
	}
	if after[imgID] != 0 || live[key] != 0 {
		t.Fatalf("记录 INV-MEDIA-007 现状边界：CDC 硬删后保护读数与活引用均为 0，实际 protected=%d live=%d", after[imgID], live[key])
	}
}

type uncoveredCollectionRow struct {
	ID    ctype.ID `gorm:"primaryKey;autoIncrement:false"`
	Cover string
}

func (uncoveredCollectionRow) TableName() string { return "collection_models" }

type uncoveredProjectRow struct {
	ID    ctype.ID `gorm:"primaryKey;autoIncrement:false"`
	Cover string
}

func (uncoveredProjectRow) TableName() string { return "project_models" }

type uncoveredChatMsgRow struct {
	ID      ctype.ID `gorm:"primaryKey;autoIncrement:false"`
	Content string
}

func (uncoveredChatMsgRow) TableName() string { return "chat_msg_models" }

// TestOrphanStore_BoundaryUncoveredTablesReturnZeroLiveRefs 钉住已证伪不变量 INV-MEDIA-006 现状边界：
// OrphanStore.LiveRefs 仅扫描 4 张表，合集封面 / 项目封面 / 私信图片表中的存活引用不会被计入。
func TestOrphanStore_BoundaryUncoveredTablesReturnZeroLiveRefs(t *testing.T) {
	ctx := context.Background()
	db := newOrphanDB(t)
	if err := db.AutoMigrate(&uncoveredCollectionRow{}, &uncoveredProjectRow{}, &uncoveredChatMsgRow{}); err != nil {
		t.Fatalf("建未覆盖引用源表失败: %v", err)
	}
	store := mediamysql.NewOrphanStore(db, func() conf.QiNiu { return conf.QiNiu{Prefix: testPrefix} })

	colKey := testPrefix + "/images/20261207/collection-cover"
	prjKey := testPrefix + "/images/20261207/project-cover"
	chatKey := testPrefix + "/images/20261207/chat-image"
	_ = db.Create(&uncoveredCollectionRow{ID: ctype.NewID(301), Cover: testCDNHost + colKey}).Error
	_ = db.Create(&uncoveredProjectRow{ID: ctype.NewID(302), Cover: testCDNHost + prjKey}).Error
	_ = db.Create(&uncoveredChatMsgRow{ID: ctype.NewID(303), Content: testCDNHost + chatKey}).Error

	live, err := store.LiveRefs(ctx, []string{colKey, prjKey, chatKey})
	if err != nil {
		t.Fatalf("LiveRefs 失败: %v", err)
	}
	if live[colKey] != 0 || live[prjKey] != 0 || live[chatKey] != 0 {
		t.Fatalf("记录 INV-MEDIA-006 现状边界：三张未登记表当前 LiveRefs 均为 0，实际 %+v", live)
	}
}
