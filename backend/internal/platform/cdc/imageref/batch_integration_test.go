//go:build integration

package imageref

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/image_ref_enum"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/testkit/mysqlcontainer"
	"myblogx/internal/testkit/schema"

	"github.com/go-mysql-org/go-mysql/canal"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/gorm"
)

func TestOnRowBatchedInsertUpdateAndDelete(t *testing.T) {
	db := mysqlcontainer.DB(t, &schema.ImageRow{}, &schema.ImageRefRow{}, &deadletter.Record{})
	qiNiu := conf.QiNiu{Prefix: "blogx"}

	imgIDs := make([]ctype.ID, 5)
	for i := 0; i < 5; i++ {
		key := fmt.Sprintf("blogx/images/img-%d.png", i)
		img := schema.ImageRow{
			ObjectKey: key,
			Hash:      fmt.Sprintf("h-%d", i),
			URL:       "https://cdn.example.com/" + key,
			FileName:  fmt.Sprintf("img-%d.png", i),
			UserID:    ctype.NewID(1),
		}
		if err := db.Create(&img).Error; err != nil {
			t.Fatalf("seed image %d: %v", i, err)
		}
		imgIDs[i] = img.ID
	}

	// Pre-seed a ref for article 24 which arrives soft-deleted in the batch -> must be cleared!
	softDeletedArtID := ctype.NewID(301900000000010024)
	if err := db.Create(&schema.ImageRefRow{
		ImageID:  imgIDs[0],
		RefType:  image_ref_enum.RefTypeArticle,
		OwnerID:  softDeletedArtID,
		Field:    image_ref_enum.RefFieldArticleCover,
		Position: 0,
	}).Error; err != nil {
		t.Fatalf("seed pre-existing ref: %v", err)
	}

	var queries atomic.Int64
	inc := func(*gorm.DB) { queries.Add(1) }
	_ = db.Callback().Query().After("gorm:query").Register("test:q", inc)
	_ = db.Callback().Create().After("gorm:create").Register("test:c", inc)
	_ = db.Callback().Delete().After("gorm:delete").Register("test:d", inc)

	r := &River{
		db:    db,
		qiNiu: func() conf.QiNiu { return qiNiu },
	}
	h := &eventHandler{river: r}

	cols := []mysqlschema.TableColumn{
		{Name: "id"},
		{Name: "content"},
		{Name: "cover"},
		{Name: "deleted_at"},
	}

	rows := make([][]any, 0, 26)
	for i := 0; i < 23; i++ {
		artID := ctype.NewID(uint64(301900000000010000 + i))
		idx := i % 5
		content := fmt.Sprintf("![p](https://cdn.example.com/blogx/images/img-%d.png?q=80)", idx)
		cover := fmt.Sprintf("https://cdn.example.com/blogx/images/img-%d.png", (idx+1)%5)
		rows = append(rows, []any{artID.Uint64(), content, cover, nil})
	}
	// Duplicate ownerID in same event: latest row must win without unique-key violation!
	dupArtID := ctype.NewID(301900000000010000)
	rows = append(rows, []any{
		dupArtID.Uint64(),
		"![p](https://cdn.example.com/blogx/images/img-4.png)",
		"",
		nil,
	})
	// Soft-deleted article in batch -> existing ref must be hard-deleted (media_audit_imageref.tla).
	rows = append(rows, []any{
		softDeletedArtID.Uint64(),
		"![p](https://cdn.example.com/blogx/images/img-0.png)",
		"https://cdn.example.com/blogx/images/img-0.png",
		time.Now(),
	})

	queries.Store(0)
	if err := h.OnRow(&canal.RowsEvent{
		Action: canal.InsertAction,
		Table:  &mysqlschema.Table{Schema: "blogx", Name: "article_models", Columns: cols},
		Rows:   rows,
	}); err != nil {
		t.Fatalf("batched InsertAction failed: %v", err)
	}
	insertQueries := queries.Load()
	if insertQueries > 6 {
		t.Fatalf("batched InsertAction should coalesce SQL queries (want <=6, got %d)", insertQueries)
	}

	// Verify exact ref count: 22 articles * 2 refs + 1 dup article * 1 ref + 0 for softDeleted = 45 refs.
	var totalRefs int64
	if err := db.Model(&schema.ImageRefRow{}).Count(&totalRefs).Error; err != nil {
		t.Fatalf("count refs: %v", err)
	}
	if totalRefs != 45 {
		t.Fatalf("expected 45 total image_ref_models rows, got %d", totalRefs)
	}

	// Verify soft-deleted article has 0 refs.
	var deletedRefs int64
	_ = db.Model(&schema.ImageRefRow{}).Where("owner_id = ?", softDeletedArtID).Count(&deletedRefs).Error
	if deletedRefs != 0 {
		t.Fatalf("soft-deleted article should have 0 refs, got %d", deletedRefs)
	}

	// Verify duplicate ownerID took the latest row (only img-4, 1 ref).
	var dupRows []schema.ImageRefRow
	_ = db.Where("owner_id = ?", dupArtID).Find(&dupRows).Error
	if len(dupRows) != 1 || dupRows[0].ImageID != imgIDs[4] {
		t.Fatalf("duplicate ownerID should take latest row (img-4), got %+v", dupRows)
	}

	// Batched DeleteAction across all 23 active articles should execute 1 DELETE query.
	delRows := make([][]any, 0, 23)
	for i := 0; i < 23; i++ {
		artID := ctype.NewID(uint64(301900000000010000 + i))
		delRows = append(delRows, []any{artID.Uint64()})
	}
	queries.Store(0)
	if err := h.OnRow(&canal.RowsEvent{
		Action: canal.DeleteAction,
		Table: &mysqlschema.Table{
			Schema:  "blogx",
			Name:    "article_models",
			Columns: []mysqlschema.TableColumn{{Name: "id"}},
		},
		Rows: delRows,
	}); err != nil {
		t.Fatalf("batched DeleteAction failed: %v", err)
	}
	if delQueries := queries.Load(); delQueries != 1 {
		t.Fatalf("batched DeleteAction for 23 rows should take 1 DELETE query, got %d", delQueries)
	}

	_ = db.Model(&schema.ImageRefRow{}).Count(&totalRefs).Error
	if totalRefs != 0 {
		t.Fatalf("expected 0 refs after batched DeleteAction, got %d", totalRefs)
	}
}
