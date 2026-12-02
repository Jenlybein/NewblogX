package deadletter_test

import (
	"errors"
	"testing"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"

	"gorm.io/gorm"
)

func TestQueryCountAndGetByIDHandleNilDB(t *testing.T) {
	list, err := deadletter.Query(nil, deadletter.QueryOption{Key: "timeout"})
	if err != nil || list != nil {
		t.Fatalf("Query(nil) expected (nil, nil), got (%v, %v)", list, err)
	}

	total, err := deadletter.Count(nil, deadletter.QueryOption{Key: "timeout"})
	if err != nil || total != 0 {
		t.Fatalf("Count(nil) expected (0, nil), got (%d, %v)", total, err)
	}

	if _, err := deadletter.GetByID(nil, ctype.NewID(1)); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("GetByID(nil, id) expected gorm.ErrRecordNotFound, got %v", err)
	}
	if _, err := deadletter.GetByID(&gorm.DB{}, ""); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("GetByID(db, empty) expected gorm.ErrRecordNotFound, got %v", err)
	}
}
