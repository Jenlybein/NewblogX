package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"myblogx/internal/article/domain"
	"myblogx/internal/kernel/ctype"
)

func TestCuratedEntityLifecycle(t *testing.T) {
	t.Parallel()
	errReq := errors.New("title_required")
	errLong := errors.New("title_too_long")
	t0 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	if _, err := domain.NewCuratedEntity(domain.CuratedNewParams{Title: "   "}, 8, errReq, errLong); !errors.Is(err, errReq) {
		t.Fatalf("空白标题期望 errReq，实际 %v", err)
	}
	if _, err := domain.NewCuratedEntity(domain.CuratedNewParams{Title: strings.Repeat("字", 9)}, 8, errReq, errLong); !errors.Is(err, errLong) {
		t.Fatalf("超长标题期望 errLong，实际 %v", err)
	}

	e, err := domain.NewCuratedEntity(domain.CuratedNewParams{
		ID: ctype.NewID(10), Title: "  初始标题  ", Description: "desc", Cover: "/a.png",
		CreatorID: ctype.NewID(2), Displayed: true, SortOrder: 3, Now: t0,
	}, 16, errReq, errLong)
	if err != nil {
		t.Fatalf("NewCuratedEntity 失败: %v", err)
	}
	if e.ID() != ctype.NewID(10) || e.Title() != "初始标题" || e.Description() != "desc" || e.Cover() != "/a.png" ||
		e.CreatorID() != ctype.NewID(2) || !e.Displayed() || e.SortOrder() != 3 || e.Deleted() || !e.CreatedAt().Equal(t0) || !e.UpdatedAt().Equal(t0) {
		t.Fatalf("初始字段异常: %+v", e)
	}

	if err := e.RetitleWith("", t1, 16, errReq, errLong); !errors.Is(err, errReq) {
		t.Fatalf("空标题修改期望 errReq，实际 %v", err)
	}
	if err := e.RetitleWith(" 新标题 ", t1, 16, errReq, errLong); err != nil {
		t.Fatalf("RetitleWith 失败: %v", err)
	}
	e.SetDescription("desc2", t1)
	e.SetCover("/b.png", t1)
	e.SetDisplay(false, t1)
	e.SetSortOrder(7, t1)
	e.SoftDelete(t1)
	if e.Title() != "新标题" || e.Description() != "desc2" || e.Cover() != "/b.png" || e.Displayed() || e.SortOrder() != 7 || !e.Deleted() || !e.UpdatedAt().Equal(t1) {
		t.Fatalf("变更后字段异常: %+v", e)
	}

	restored := domain.RestoreCuratedEntity(domain.CuratedRestoreParams{
		ID: ctype.NewID(11), Title: "还原", Deleted: true, CreatedAt: t0, UpdatedAt: t1,
	})
	if restored.ID() != ctype.NewID(11) || !restored.Deleted() || !restored.UpdatedAt().Equal(t1) {
		t.Fatalf("RestoreCuratedEntity 字段异常: %+v", restored)
	}
}

func TestCheckPermutation(t *testing.T) {
	t.Parallel()
	errMismatch := errors.New("order_mismatch")
	a, b, c := ctype.NewID(1), ctype.NewID(2), ctype.NewID(3)

	if err := domain.CheckPermutation([]ctype.ID{a, b, c}, []ctype.ID{c, a, b}, errMismatch); err != nil {
		t.Fatalf("合法排列不应报错: %v", err)
	}
	for _, bad := range [][]ctype.ID{{a, b}, {a, b, ctype.NewID(9)}, {a, a, b}} {
		if err := domain.CheckPermutation([]ctype.ID{a, b, c}, bad, errMismatch); !errors.Is(err, errMismatch) {
			t.Fatalf("非法输入 %v 期望 errMismatch，实际 %v", bad, err)
		}
	}
}
