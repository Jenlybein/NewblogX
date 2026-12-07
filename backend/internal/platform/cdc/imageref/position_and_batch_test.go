package imageref

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum/image_ref_enum"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"

	"github.com/go-mysql-org/go-mysql/canal"
	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
	"gorm.io/gorm"
)

func TestMasterPositionSaveReloadAndGracefulShutdown(t *testing.T) {
	dir := t.TempDir()
	m, err := loadMasterInfo(dir, nil)
	if err != nil {
		t.Fatalf("loadMasterInfo: %v", err)
	}
	if pos := m.Position(); pos.Name != "" || pos.Pos != 0 {
		t.Fatalf("fresh masterInfo should be empty, got %+v", pos)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		ctx:           ctx,
		cancel:        cancel,
		master:        m,
		syncCh:        make(chan posSaver, 16),
		flushInterval: time.Hour,
	}
	h := &eventHandler{river: r}

	r.wg.Add(1)
	go r.syncLoop()

	want := mysql.Position{Name: "mysql-bin.000042", Pos: 8888}
	if err := h.OnXID(nil, want); err != nil {
		t.Fatalf("OnXID: %v", err)
	}
	time.Sleep(15 * time.Millisecond)

	// Graceful shutdown must flush pending position to image_ref_master.yaml.
	r.cancel()
	r.wg.Wait()

	masterFile := filepath.Join(dir, masterFileName)
	if _, err := os.Stat(masterFile); err != nil {
		t.Fatalf("expected %s on disk: %v", masterFile, err)
	}

	reloaded, err := loadMasterInfo(dir, nil)
	if err != nil {
		t.Fatalf("reload masterInfo: %v", err)
	}
	if got := reloaded.Position(); got != want {
		t.Fatalf("reloaded position mismatch: got=%+v want=%+v", got, want)
	}

	// Verify OnRotate triggers immediate force save without needing shutdown.
	ctx2, cancel2 := context.WithCancel(context.Background())
	r2 := &River{
		ctx:           ctx2,
		cancel:        cancel2,
		master:        reloaded,
		syncCh:        make(chan posSaver, 16),
		flushInterval: time.Hour,
	}
	h2 := &eventHandler{river: r2}
	r2.wg.Add(1)
	go r2.syncLoop()
	defer func() {
		r2.cancel()
		r2.wg.Wait()
	}()

	rotWant := mysql.Position{Name: "mysql-bin.000043", Pos: 4}
	if err := h2.OnRotate(nil, &replication.RotateEvent{
		NextLogName: []byte(rotWant.Name),
		Position:    uint64(rotWant.Pos),
	}); err != nil {
		t.Fatalf("OnRotate: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		check, err := loadMasterInfo(dir, nil)
		if err == nil && check.Position() == rotWant {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	check, _ := loadMasterInfo(dir, nil)
	t.Fatalf("OnRotate did not persist immediately: got=%+v want=%+v", check.Position(), rotWant)
}

func TestOnRowBatchedInsertUpdateAndDelete(t *testing.T) {
	db := testutil.SetupSQLite(t, &schema.ImageRow{}, &schema.ImageRefRow{}, &deadletter.Record{})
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

func TestParseMarkdownImageURLsFastPaths(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{"empty", "   ", nil},
		{"no_images", "# Title\nPlain text without any images.", nil},
		{"markdown_only", "![a](https://cdn.example.com/1.png) text ![b](/2.png)", []string{"https://cdn.example.com/1.png", "/2.png"}},
		{"html_upper_only", `<p><IMG SRC="https://cdn.example.com/3.webp" alt="x"></p>`, []string{"https://cdn.example.com/3.webp"}},
		{"html_mixed_single_quote", `<ImG class="x" src='/4.jpg'>`, []string{"/4.jpg"}},
		{"both", "![m](/m.png)\n<img src=\"/h.png\"/>", []string{"/m.png", "/h.png"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseMarkdownImageURLs(tc.content)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseMarkdownImageURLs(%q) = %#v, want %#v", tc.content, got, tc.want)
			}
		})
	}
}
