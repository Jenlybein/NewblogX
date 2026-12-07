package river

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/testkit/schema"
	"myblogx/test/testutil"

	"github.com/elastic/go-elasticsearch/v7"
	"github.com/go-mysql-org/go-mysql/canal"
	"github.com/go-mysql-org/go-mysql/mysql"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
)

func newCountingMockES(t *testing.T, hits *atomic.Int64) *elasticsearch.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"took":1,"errors":false,"items":[]}`)
	}))
	t.Cleanup(srv.Close)

	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{srv.URL}})
	if err != nil {
		t.Fatalf("create mock es client: %v", err)
	}
	return client
}

func TestUpdateProjectionSkipsUnchangedProjectedColumns(t *testing.T) {
	db := testutil.SetupSQLite(t,
		&schema.UserRow{},
		&schema.CategoryRow{},
		&schema.TagRow{},
		&schema.ArticleRow{},
		&schema.ArticleTagRow{},
	)
	var esHits atomic.Int64
	esClient := newCountingMockES(t, &esHits)
	r := &River{db: db, es: esClient}

	user := schema.UserRow{Username: "u1", Nickname: "Alice", Avatar: "/a.png", Role: enum.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	cat := schema.CategoryRow{Title: "Backend", UserID: user.ID}
	if err := db.Create(&cat).Error; err != nil {
		t.Fatalf("seed category: %v", err)
	}
	tag := schema.TagRow{Title: "golang", Sort: 5}
	if err := db.Create(&tag).Error; err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	art := schema.ArticleRow{
		Title:            "T1",
		Abstract:         "Abs",
		Content:          "Body",
		CategoryID:       &cat.ID,
		AuthorID:         user.ID,
		PublishStatus:    enum.ArticleStatusPublished,
		VisibilityStatus: enum.ArticleVisibilityVisible,
	}
	if err := db.Create(&art).Error; err != nil {
		t.Fatalf("seed article: %v", err)
	}
	if err := db.Create(&schema.ArticleTagRow{ArticleID: art.ID, TagID: tag.ID}).Error; err != nil {
		t.Fatalf("seed article_tag: %v", err)
	}

	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	// 1. user_models: only ip/addr/token_version/updated_at changed -> must skip ES sync.
	userCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "nickname"}, {Name: "avatar"}, {Name: "role"},
		{Name: "ip"}, {Name: "addr"}, {Name: "token_version"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	esHits.Store(0)
	if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "user_models", Columns: userCols},
		Rows: [][]any{
			{user.ID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t1, nil},
			{user.ID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "2.2.2.2", "SH", int64(2), t2, nil},
		},
	}); err != nil {
		t.Fatalf("unchanged user update: %v", err)
	}
	if got := esHits.Load(); got != 0 {
		t.Fatalf("unchanged user_models UPDATE should trigger 0 ES requests, got %d", got)
	}

	// 2. user_models: nickname/avatar/role/deleted_at each triggers ES sync.
	userChangedCases := []struct {
		name  string
		after []any
	}{
		{"nickname", []any{user.ID.Uint64(), "Alice2", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"avatar", []any{user.ID.Uint64(), "Alice", "/b.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"role", []any{user.ID.Uint64(), "Alice", "/a.png", int64(enum.RoleAdmin), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"deleted_at", []any{user.ID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, t2}},
	}
	for _, tc := range userChangedCases {
		esHits.Store(0)
		if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
			Action: canal.UpdateAction,
			Table:  &mysqlschema.Table{Name: "user_models", Columns: userCols},
			Rows: [][]any{
				{user.ID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t1, nil},
				tc.after,
			},
		}); err != nil {
			t.Fatalf("user update %s: %v", tc.name, err)
		}
		if got := esHits.Load(); got == 0 {
			t.Fatalf("user_models UPDATE changing %s must trigger ES sync", tc.name)
		}
	}

	// 3. category_models: only updated_at changed -> skip; title or deleted_at -> sync.
	catCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "title"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	esHits.Store(0)
	if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "category_models", Columns: catCols},
		Rows: [][]any{
			{cat.ID.Uint64(), "Backend", t1, nil},
			{cat.ID.Uint64(), "Backend", t2, nil},
		},
	}); err != nil {
		t.Fatalf("unchanged category update: %v", err)
	}
	if got := esHits.Load(); got != 0 {
		t.Fatalf("unchanged category_models UPDATE should trigger 0 ES requests, got %d", got)
	}

	esHits.Store(0)
	if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "category_models", Columns: catCols},
		Rows: [][]any{
			{cat.ID.Uint64(), "Backend", t1, nil},
			{cat.ID.Uint64(), "Systems", t2, nil},
		},
	}); err != nil {
		t.Fatalf("changed category title: %v", err)
	}
	if got := esHits.Load(); got == 0 {
		t.Fatal("category_models UPDATE changing title must trigger ES sync")
	}

	// 4. tag_models: only updated_at changed -> skip; title or sort -> sync.
	tagCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "title"}, {Name: "sort"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	esHits.Store(0)
	if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "tag_models", Columns: tagCols},
		Rows: [][]any{
			{tag.ID.Uint64(), "golang", int64(5), t1, nil},
			{tag.ID.Uint64(), "golang", int64(5), t2, nil},
		},
	}); err != nil {
		t.Fatalf("unchanged tag update: %v", err)
	}
	if got := esHits.Load(); got != 0 {
		t.Fatalf("unchanged tag_models UPDATE should trigger 0 ES requests, got %d", got)
	}

	for _, after := range [][]any{
		{tag.ID.Uint64(), "go", int64(5), t2, nil},
		{tag.ID.Uint64(), "golang", int64(99), t2, nil},
		{tag.ID.Uint64(), "golang", int64(5), t2, t2},
	} {
		esHits.Store(0)
		if _, err := r.handleArticleSearchProjectionEvent(&canal.RowsEvent{
			Action: canal.UpdateAction,
			Table:  &mysqlschema.Table{Name: "tag_models", Columns: tagCols},
			Rows: [][]any{
				{tag.ID.Uint64(), "golang", int64(5), t1, nil},
				after,
			},
		}); err != nil {
			t.Fatalf("changed tag update: %v", err)
		}
		if got := esHits.Load(); got == 0 {
			t.Fatalf("tag_models UPDATE changing projected col (%v) must trigger ES sync", after)
		}
	}
}

func TestSyncLoopPersistsPendingPositionOnGracefulShutdown(t *testing.T) {
	dir := t.TempDir()
	master, err := loadMasterInfo(dir, nil)
	if err != nil {
		t.Fatalf("loadMasterInfo: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		ctx:    ctx,
		cancel: cancel,
		master: master,
		syncCh: make(chan posSaver, 16),
	}

	r.wg.Add(1)
	go r.syncLoop()

	want := mysql.Position{Name: "mysql-bin.000009", Pos: 9999}
	// Non-force position arriving immediately (< 3s flushInterval, < 1s master throttle).
	r.syncCh <- posSaver{pos: want, force: false}
	time.Sleep(15 * time.Millisecond)

	// Graceful shutdown must persist the pending position even inside throttle window.
	r.cancel()
	r.wg.Wait()

	reloaded, err := loadMasterInfo(dir, nil)
	if err != nil {
		t.Fatalf("reload masterInfo: %v", err)
	}
	if got := reloaded.Position(); got != want {
		t.Fatalf("graceful shutdown lost pending position: got=%+v want=%+v", got, want)
	}
}

func TestSyncLoopFlushesPendingPositionOnTick(t *testing.T) {
	dir := t.TempDir()
	master, err := loadMasterInfo(dir, nil)
	if err != nil {
		t.Fatalf("loadMasterInfo: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		ctx:           ctx,
		cancel:        cancel,
		master:        master,
		syncCh:        make(chan posSaver, 16),
		flushInterval: 30 * time.Millisecond,
	}

	r.wg.Add(1)
	go r.syncLoop()
	defer func() {
		r.cancel()
		r.wg.Wait()
	}()

	want := mysql.Position{Name: "mysql-bin.000010", Pos: 4321}
	r.syncCh <- posSaver{pos: want, force: false}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		reloaded, err := loadMasterInfo(dir, nil)
		if err == nil && reloaded.Position() == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	reloaded, _ := loadMasterInfo(dir, nil)
	t.Fatalf("periodic flush did not persist pending position: got=%+v want=%+v", reloaded.Position(), want)
}

func TestCollectArticleModelDeltasFastEqualityTypes(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Second)
	id := ctype.NewID(301900000000000077)

	ev := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table: &mysqlschema.Table{
			Name: "article_models",
			Columns: []mysqlschema.TableColumn{
				{Name: "id"},
				{Name: "title"},
				{Name: "content"},
				{Name: "view_count"},
				{Name: "updated_at"},
				{Name: "comments_toggle"},
				{Name: "deleted_at"},
			},
		},
		Rows: [][]any{
			{id.Uint64(), "Same", []byte("raw"), int64(10), t1, int8(1), nil},
			{id.Uint64(), "Same", []byte("raw"), int64(11), t2, int8(1), nil},
		},
	}

	deltas := collectArticleModelDeltas(ev)
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	if len(deltas[0].Changed) != 2 {
		t.Fatalf("expected exactly 2 changed columns (view_count, updated_at), got %+v", deltas[0].Changed)
	}
	if deltas[0].Changed["view_count"] != int64(11) || deltas[0].Changed["updated_at"] != t2 {
		t.Fatalf("unexpected delta values: %+v", deltas[0].Changed)
	}
}
