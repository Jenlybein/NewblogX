package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/media/app"
	"myblogx/internal/media/apptest"
	"myblogx/internal/media/domain"
)

type spyViolationRecorder struct {
	mu    sync.Mutex
	calls int
}

func (r *spyViolationRecorder) RecordImageViolation(_ context.Context, _, _ ctype.ID, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return nil
}

func (r *spyViolationRecorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type hookRepo struct {
	*apptest.Repo
	onAfterFindByID func(img domain.Image)
}

func (r *hookRepo) FindByID(ctx context.Context, id domain.ImageID) (domain.Image, error) {
	img, err := r.Repo.FindByID(ctx, id)
	if err == nil && r.onAfterFindByID != nil {
		hook := r.onAfterFindByID
		r.onAfterFindByID = nil
		hook(img)
	}
	return img, err
}

// TestAuditCAS_ConcurrentPassCannotOverwriteBlock 对应 INV-MEDIA-001 / INV-MEDIA-002：
// 同步 CensorNow 返回 pass 前，并发七牛回调已把图片判为 block（终局）；
// CensorNow 回写时不得把 block 翻回 pass，且上传快照不得暴露可见 URL。
func TestAuditCAS_ConcurrentPassCannotOverwriteBlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.AuditEnabled = true
	cfg.AuditGateEnabled = true
	cfg.AuditAutoDelete = true

	repo := apptest.NewRepo()
	viol := &spyViolationRecorder{}
	storage := &orderCheckStorage{censorStorage: censorStorage{suggestion: "pass"}}
	svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), storage,
		&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })
	svc.SetViolationRecorder(viol)

	created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	storage.onCensor = func() {
		if cbErr := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "block")); cbErr != nil {
			t.Errorf("并发 block 回调失败: %v", cbErr)
		}
	}

	confirmed, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
	if err != nil {
		t.Fatalf("确认上传失败: %v", err)
	}

	got, err := repo.FindByID(ctx, confirmed.Image.ID)
	if err != nil {
		t.Fatalf("读取图片失败: %v", err)
	}
	if got.Status != domain.StatusBlocked {
		t.Fatalf("并发 pass 覆盖了终局 block: got=%s want=block", got.Status)
	}
	if confirmed.Snapshot.AuditStatus != domain.StatusBlocked || confirmed.Snapshot.URL != "" {
		t.Fatalf("被并发 block 的图片快照必须反映 block 且隐藏 URL: %+v", confirmed.Snapshot)
	}
	if viol.Count() != 1 {
		t.Fatalf("违规计分应记 1 次，实际 %d", viol.Count())
	}
}

// TestAuditCAS_ConcurrentBlockUpgradesPassAndScoresOnce 验证：
//  1. 回调先落 pass、同步机审返回 block 时，CAS 失配重读后仍按严重度格升级为 block；
//  2. 回调先落 block、同步机审也返回 block 时，不重复上报违规计分。
func TestAuditCAS_ConcurrentBlockUpgradesPassAndScoresOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("并发pass后block仍升级", func(t *testing.T) {
		t.Parallel()
		cfg := purposeCfg()
		cfg.AuditEnabled = true
		cfg.AuditGateEnabled = true
		cfg.AuditAutoDelete = true

		repo := apptest.NewRepo()
		viol := &spyViolationRecorder{}
		storage := &orderCheckStorage{censorStorage: censorStorage{suggestion: "block"}}
		svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), storage,
			&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })
		svc.SetViolationRecorder(viol)

		created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
		if err != nil {
			t.Fatalf("创建任务失败: %v", err)
		}
		storage.onCensor = func() {
			if cbErr := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "pass")); cbErr != nil {
				t.Errorf("并发 pass 回调失败: %v", cbErr)
			}
		}

		confirmed, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
		if err != nil {
			t.Fatalf("确认上传失败: %v", err)
		}
		got, _ := repo.FindByID(ctx, confirmed.Image.ID)
		if got.Status != domain.StatusBlocked {
			t.Fatalf("block 必须升级覆盖 pass: got=%s want=block", got.Status)
		}
		if viol.Count() != 1 {
			t.Fatalf("违规计分应记 1 次，实际 %d", viol.Count())
		}
	})

	t.Run("双通道并发block只记一次违规", func(t *testing.T) {
		t.Parallel()
		cfg := purposeCfg()
		cfg.AuditEnabled = true
		cfg.AuditAutoDelete = true

		repo := apptest.NewRepo()
		viol := &spyViolationRecorder{}
		storage := &orderCheckStorage{censorStorage: censorStorage{suggestion: "block"}}
		svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), storage,
			&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })
		svc.SetViolationRecorder(viol)

		created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
		if err != nil {
			t.Fatalf("创建任务失败: %v", err)
		}
		storage.onCensor = func() {
			if cbErr := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "block")); cbErr != nil {
				t.Errorf("并发 block 回调失败: %v", cbErr)
			}
		}

		if _, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey); err != nil {
			t.Fatalf("确认上传失败: %v", err)
		}
		if viol.Count() != 1 {
			t.Fatalf("并发双 block 不得重复记分: got=%d want=1", viol.Count())
		}
	})
}

// TestAuditCAS_ConcurrentApproveRejectedWhenBlockedInFlight 验证人工放行读到 review 后，
// 若并发回调先落 block，ApproveAudit 必须拒绝放行且库中保持 block。
func TestAuditCAS_ConcurrentApproveRejectedWhenBlockedInFlight(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.AuditEnabled = true
	cfg.AuditAutoDelete = true

	repo := &hookRepo{Repo: apptest.NewRepo()}
	storage := &censorStorage{suggestion: "review"}
	svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), storage,
		&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })
	img := createAndConfirm(t, svc)

	repo.onAfterFindByID = func(_ domain.Image) {
		if cbErr := svc.HandleAuditCallback(ctx, auditBody(img.ObjectKey, "block")); cbErr != nil {
			t.Errorf("并发 block 回调失败: %v", cbErr)
		}
	}

	_, err := svc.ApproveAudit(ctx, img.ID)
	var appErr *apperr.Error
	if !apperr.IsCode(err, apperr.CodeImageAuditInvalid) || !errors.As(err, &appErr) || !strings.Contains(appErr.UserMessage(), "不能放行") {
		t.Fatalf("并发 block 后人工放行应报 CodeImageAuditInvalid(不能放行)，实际 err=%v", err)
	}
	got, _ := repo.Repo.FindByID(ctx, img.ID)
	if got.Status != domain.StatusBlocked {
		t.Fatalf("库中应保持 block，实际 %s", got.Status)
	}
}

type hookAuditStore struct {
	*apptest.AuditStore
	onBeforeStore func(key, status string)
}

func (s *hookAuditStore) Store(ctx context.Context, objectKey, status string, ttl time.Duration) error {
	if s.onBeforeStore != nil {
		hook := s.onBeforeStore
		s.onBeforeStore = nil
		hook(objectKey, status)
	}
	return s.AuditStore.Store(ctx, objectKey, status, ttl)
}

// TestEarlyCallback_StrictestWinsAndNoLostWakeup 对应 INV-MEDIA-004：
//  1. 两条早到回调先 block 后 pass，入库时必须应用更严的 block；
//  2. 早到 block 回调 FindByObjectKey 未命中后、Store 之前，persist() 完成 Create + Consume(未命中) + CensorNow(pass)，
//     回调 Store 后经 Dekker 回查必须仍把图片升级为 block（不丢唤醒）。
func TestEarlyCallback_StrictestWinsAndNoLostWakeup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("早到回调先block后pass取最严", func(t *testing.T) {
		t.Parallel()
		cfg := purposeCfg()
		cfg.AuditEnabled = true
		cfg.AuditGateEnabled = true
		cfg.AuditAutoDelete = true

		repo := apptest.NewRepo()
		audits := apptest.NewAuditStore()
		storage := &censorStorage{suggestion: "pass"}
		svc := app.New(repo, apptest.NewTaskStore(), audits, storage,
			&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })

		created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
		if err != nil {
			t.Fatalf("创建任务失败: %v", err)
		}
		if err := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "block")); err != nil {
			t.Fatalf("早到 block 回调失败: %v", err)
		}
		if err := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "pass")); err != nil {
			t.Fatalf("早到 pass 回调失败: %v", err)
		}

		confirmed, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
		if err != nil {
			t.Fatalf("确认上传失败: %v", err)
		}
		if confirmed.Image.Status != domain.StatusBlocked || confirmed.Snapshot.URL != "" {
			t.Fatalf("应应用更严的 block 且隐藏 URL，实际 status=%s url=%q", confirmed.Image.Status, confirmed.Snapshot.URL)
		}
	})

	t.Run("Dekker回查消除早到回调丢唤醒", func(t *testing.T) {
		t.Parallel()
		cfg := purposeCfg()
		cfg.AuditEnabled = true
		cfg.AuditGateEnabled = true
		cfg.AuditAutoDelete = true

		repo := apptest.NewRepo()
		audits := &hookAuditStore{AuditStore: apptest.NewAuditStore()}
		storage := &censorStorage{suggestion: "pass"}
		svc := app.New(repo, apptest.NewTaskStore(), audits, storage,
			&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })

		created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
		if err != nil {
			t.Fatalf("创建任务失败: %v", err)
		}

		var imageID domain.ImageID
		audits.onBeforeStore = func(_, _ string) {
			// 在早到回调 FindByObjectKey(miss) 与 Store("block") 之间，
			// persist() 完成 Create -> Consume(miss) -> CensorNow("pass")。
			res, cErr := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
			if cErr != nil {
				t.Errorf("并发 ConfirmByUser 失败: %v", cErr)
				return
			}
			imageID = res.Image.ID
		}

		if err := svc.HandleAuditCallback(ctx, auditBody(created.Task.ObjectKey, "block")); err != nil {
			t.Fatalf("处理早到 block 回调失败: %v", err)
		}
		got, err := repo.FindByID(ctx, imageID)
		if err != nil {
			t.Fatalf("读取图片失败: %v", err)
		}
		if got.Status != domain.StatusBlocked {
			t.Fatalf("早到 block 回调丢唤醒：库中仍为 %s，期望 block", got.Status)
		}
		if left, found, _ := audits.Consume(ctx, created.Task.ObjectKey); found {
			t.Fatalf("暂存键应已被消费清理，实际残留 %q", left)
		}
	})
}

type captureQueryRepo struct {
	*apptest.Repo
	lastQuery domain.Query
}

func (r *captureQueryRepo) List(ctx context.Context, q domain.Query) ([]domain.Image, int64, error) {
	r.lastQuery = q
	return r.Repo.List(ctx, q)
}

// TestSweepAuditTimeout_NoStarvationWhenManyFreshPending 钉住超时扫描必须向仓储下推 EndAt，
// 否则按 id DESC 排序且 Limit=100 时，>=100 条新 pending 图会永久饿死更老的超时图。
func TestSweepAuditTimeout_NoStarvationWhenManyFreshPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.AuditEnabled = true
	repo := &captureQueryRepo{Repo: apptest.NewRepo()}
	svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), &censorStorage{},
		&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })

	cutoff := apptest.Clock{}.Now()
	oldImg := &domain.Image{
		UserID:    ctype.NewID(1),
		Bucket:    cfg.Bucket,
		ObjectKey: "old-pending",
		Hash:      "hash-old",
		Status:    domain.StatusPending,
		CreatedAt: cutoff.Add(-10 * time.Minute),
	}
	if err := repo.Create(ctx, oldImg); err != nil {
		t.Fatalf("造旧 pending 图失败: %v", err)
	}
	for i := 0; i < 105; i++ {
		fresh := &domain.Image{
			UserID:    ctype.NewID(1),
			Bucket:    cfg.Bucket,
			ObjectKey: fmt.Sprintf("fresh-%d", i),
			Hash:      fmt.Sprintf("hash-fresh-%d", i),
			Status:    domain.StatusPending,
			CreatedAt: cutoff.Add(time.Minute),
		}
		if err := repo.Create(ctx, fresh); err != nil {
			t.Fatalf("造新 pending 图失败: %v", err)
		}
	}

	moved, err := svc.SweepAuditTimeout(ctx, cutoff.Unix())
	if err != nil {
		t.Fatalf("超时扫描失败: %v", err)
	}
	if repo.lastQuery.EndAt == nil || !repo.lastQuery.EndAt.Equal(time.Unix(cutoff.Unix(), 0)) {
		t.Fatalf("SweepAuditTimeout 必须设置 EndAt 避免被新 pending 饿死，实际 EndAt=%v", repo.lastQuery.EndAt)
	}
	if moved != 1 {
		t.Fatalf("应转人工 1 条旧 pending 图，实际 %d", moved)
	}
}
