package river

import (
	"context"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/kernel/enum"
	"myblogx/internal/platform/cdc/canalbase"

	"github.com/go-mysql-org/go-mysql/canal"
	"github.com/go-mysql-org/go-mysql/mysql"
	mysqlschema "github.com/go-mysql-org/go-mysql/schema"
)

func TestCollectChangedRowsIDsPureFilter(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	userID := ctype.NewID(301900000000000101)
	catID := ctype.NewID(301900000000000202)
	tagID := ctype.NewID(301900000000000303)

	// Pure non-DB check: unchanged projected columns skip BEFORE touching r.db or r.es.
	r := &River{}

	userCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "nickname"}, {Name: "avatar"}, {Name: "role"},
		{Name: "ip"}, {Name: "addr"}, {Name: "token_version"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	unchangedUserEv := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "user_models", Columns: userCols},
		Rows: [][]any{
			{userID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t1, nil},
			{userID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "2.2.2.2", "SH", int64(2), t2, nil},
		},
	}
	if ids := collectChangedRowsIDs(unchangedUserEv, "id", userProjectedColumns); len(ids) != 0 {
		t.Fatalf("unchanged user_models UPDATE should yield 0 IDs, got %v", ids)
	}
	if handled, err := r.handleArticleSearchProjectionEvent(unchangedUserEv); !handled || err != nil {
		t.Fatalf("unchanged user_models UPDATE should short-circuit without DB/ES: handled=%v err=%v", handled, err)
	}

	for _, tc := range []struct {
		name  string
		after []any
	}{
		{"nickname", []any{userID.Uint64(), "Alice2", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"avatar", []any{userID.Uint64(), "Alice", "/b.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"role", []any{userID.Uint64(), "Alice", "/a.png", int64(enum.RoleAdmin), "1.1.1.1", "BJ", int64(1), t2, nil}},
		{"deleted_at", []any{userID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t2, t2}},
	} {
		ev := &canal.RowsEvent{
			Action: canal.UpdateAction,
			Table:  &mysqlschema.Table{Name: "user_models", Columns: userCols},
			Rows: [][]any{
				{userID.Uint64(), "Alice", "/a.png", int64(enum.RoleUser), "1.1.1.1", "BJ", int64(1), t1, nil},
				tc.after,
			},
		}
		ids := collectChangedRowsIDs(ev, "id", userProjectedColumns)
		if len(ids) != 1 || ids[0] != userID {
			t.Fatalf("user_models UPDATE changing %s want [%s], got %v", tc.name, userID, ids)
		}
	}

	catCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "title"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	unchangedCatEv := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "category_models", Columns: catCols},
		Rows: [][]any{
			{catID.Uint64(), "Backend", t1, nil},
			{catID.Uint64(), "Backend", t2, nil},
		},
	}
	if handled, err := r.handleArticleSearchProjectionEvent(unchangedCatEv); !handled || err != nil {
		t.Fatalf("unchanged category_models UPDATE should short-circuit without DB/ES: handled=%v err=%v", handled, err)
	}
	changedCatEv := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "category_models", Columns: catCols},
		Rows: [][]any{
			{catID.Uint64(), "Backend", t1, nil},
			{catID.Uint64(), "Systems", t2, nil},
		},
	}
	if ids := collectChangedRowsIDs(changedCatEv, "id", categoryProjectedColumns); len(ids) != 1 || ids[0] != catID {
		t.Fatalf("changed category_models UPDATE want [%s], got %v", catID, ids)
	}

	tagCols := []mysqlschema.TableColumn{
		{Name: "id"}, {Name: "title"}, {Name: "sort"}, {Name: "updated_at"}, {Name: "deleted_at"},
	}
	unchangedTagEv := &canal.RowsEvent{
		Action: canal.UpdateAction,
		Table:  &mysqlschema.Table{Name: "tag_models", Columns: tagCols},
		Rows: [][]any{
			{tagID.Uint64(), "golang", int64(5), t1, nil},
			{tagID.Uint64(), "golang", int64(5), t2, nil},
		},
	}
	if handled, err := r.handleArticleSearchProjectionEvent(unchangedTagEv); !handled || err != nil {
		t.Fatalf("unchanged tag_models UPDATE should short-circuit without DB/ES: handled=%v err=%v", handled, err)
	}
	for _, after := range [][]any{
		{tagID.Uint64(), "go", int64(5), t2, nil},
		{tagID.Uint64(), "golang", int64(99), t2, nil},
		{tagID.Uint64(), "golang", int64(5), t2, t2},
	} {
		ev := &canal.RowsEvent{
			Action: canal.UpdateAction,
			Table:  &mysqlschema.Table{Name: "tag_models", Columns: tagCols},
			Rows: [][]any{
				{tagID.Uint64(), "golang", int64(5), t1, nil},
				after,
			},
		}
		if ids := collectChangedRowsIDs(ev, "id", tagProjectedColumns); len(ids) != 1 || ids[0] != tagID {
			t.Fatalf("changed tag_models UPDATE (%v) want [%s], got %v", after, tagID, ids)
		}
	}
}

func TestSyncLoopPersistsPendingPositionOnGracefulShutdown(t *testing.T) {
	dir := t.TempDir()
	master, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo: %v", err)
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

	reloaded, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("reload MasterInfo: %v", err)
	}
	if got := reloaded.Position(); got != want {
		t.Fatalf("graceful shutdown lost pending position: got=%+v want=%+v", got, want)
	}
}

func TestSyncLoopFlushesPendingPositionOnTick(t *testing.T) {
	dir := t.TempDir()
	master, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo: %v", err)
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
		reloaded, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
		if err == nil && reloaded.Position() == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	reloaded, _ := canalbase.LoadMasterInfo(dir, masterFileName, nil)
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
