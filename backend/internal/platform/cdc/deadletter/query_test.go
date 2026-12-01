package deadletter_test

import (
	"errors"
	"testing"
	"time"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/idgen"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newIsolatedDB(t *testing.T) *gorm.DB {
	t.Helper()
	if !idgen.MustReady() {
		if err := idgen.Init(1); err != nil {
			t.Fatalf("init idgen failed: %v", err)
		}
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(&deadletter.Record{}); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	return db
}

func TestQueryAndCountFilters(t *testing.T) {
	db := newIsolatedDB(t)
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)

	records := []*deadletter.Record{
		{
			Stream:      "es_projection",
			CdcJobID:    "proj-article-1001",
			SourceTable: "article_models",
			Action:      "update",
			TargetKey:   "article:1001",
			PayloadJSON: `{"article_id":"1001"}`,
			RetryCount:  3,
			Status:      deadletter.StatusPending,
			ErrorCode:   "ES_TIMEOUT",
			ErrorMsg:    "context deadline exceeded on node-2",
			CreatedAt:   base.Add(-2 * time.Hour),
			UpdatedAt:   base.Add(-2 * time.Hour),
		},
		{
			Stream:      "outbox_relay",
			CdcJobID:    "outbox-notif-2002",
			SourceTable: "outbox_event_models",
			Action:      "dispatch",
			TargetKey:   "notif:2002",
			PayloadJSON: `{"event_id":"2002","kind":"mention"}`,
			RetryCount:  1,
			Status:      deadletter.StatusResolved,
			ErrorCode:   "WEBHOOK_500",
			ErrorMsg:    "upstream internal error",
			CreatedAt:   base.Add(-26 * time.Hour),
			UpdatedAt:   base.Add(-1 * time.Hour),
		},
	}
	for _, rec := range records {
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed record failed: %v", err)
		}
	}

	t.Run("filter by key across job_id, source_table, target_key, error_code, error_msg", func(t *testing.T) {
		for _, kw := range []string{"1001", "article_models", "article:1001", "ES_TIMEOUT", "node-2"} {
			list, err := deadletter.Query(db, deadletter.QueryOption{Key: kw})
			if err != nil {
				t.Fatalf("query key=%q failed: %v", kw, err)
			}
			total, err := deadletter.Count(db, deadletter.QueryOption{Key: kw})
			if err != nil {
				t.Fatalf("count key=%q failed: %v", kw, err)
			}
			if len(list) != 1 || total != 1 || list[0].CdcJobID != "proj-article-1001" {
				t.Fatalf("key=%q want 1 match proj-article-1001, got len=%d total=%d", kw, len(list), total)
			}
		}
	})

	t.Run("filter by source_table, action, error_code", func(t *testing.T) {
		list, err := deadletter.Query(db, deadletter.QueryOption{
			SourceTable: "outbox_event_models",
			Action:      "dispatch",
			ErrorCode:   "WEBHOOK_500",
		})
		if err != nil {
			t.Fatalf("query failed: %v", err)
		}
		if len(list) != 1 || list[0].CdcJobID != "outbox-notif-2002" {
			t.Fatalf("expected outbox-notif-2002, got %+v", list)
		}
	})

	t.Run("filter by created_at start_at and end_at", func(t *testing.T) {
		start := base.Add(-4 * time.Hour)
		end := base
		list, err := deadletter.Query(db, deadletter.QueryOption{
			StartAt: &start,
			EndAt:   &end,
		})
		if err != nil {
			t.Fatalf("query failed: %v", err)
		}
		total, err := deadletter.Count(db, deadletter.QueryOption{
			StartAt: &start,
			EndAt:   &end,
		})
		if err != nil {
			t.Fatalf("count failed: %v", err)
		}
		if len(list) != 1 || total != 1 || list[0].CdcJobID != "proj-article-1001" {
			t.Fatalf("expected only recent record, got len=%d total=%d", len(list), total)
		}
	})

	t.Run("GetByID returns full payload_json and not found on missing ID", func(t *testing.T) {
		got, err := deadletter.GetByID(db, records[1].ID)
		if err != nil {
			t.Fatalf("GetByID failed: %v", err)
		}
		if got.PayloadJSON != `{"event_id":"2002","kind":"mention"}` {
			t.Fatalf("unexpected payload_json: %q", got.PayloadJSON)
		}

		_, err = deadletter.GetByID(db, ctype.ID("999999999"))
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
		}
	})
}
