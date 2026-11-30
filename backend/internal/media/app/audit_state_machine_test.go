package app_test

import (
	"context"
	"strings"
	"testing"

	"myblogx/conf"
	"myblogx/internal/media/app"
	"myblogx/internal/media/apptest"
	"myblogx/internal/media/domain"
	"myblogx/internal/platform/imagedisplay"
)

type spyDisplayPolicy struct {
	signed []string
}

func (p *spyDisplayPolicy) Visible(_ context.Context, urls []string) (map[string]bool, error) {
	out := make(map[string]bool, len(urls))
	for _, u := range urls {
		out[u] = true
	}
	return out, nil
}

func (p *spyDisplayPolicy) Sign(keyWithStyle string) string {
	p.signed = append(p.signed, keyWithStyle)
	return "https://cdn.example.com/" + keyWithStyle + "?token=signed"
}

// TestTransitionLattice_回调不能把疑似翻回通过_也不能把通过降回待审 钉住严重度格（G）。
func TestTransitionLattice_回调不能把疑似翻回通过_也不能把通过降回待审(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. 主动审核判 review -> 禁用存储对象（H）-> 迟到的自动 pass 回调不得翻回 pass（G）。
	storage := &censorStorage{suggestion: "review"}
	svc, repo := newCensoredService(storage)
	img := createAndConfirm(t, svc)

	if img.Status != domain.StatusReviewing {
		t.Fatalf("主动审核判 review 后应为 review，实际 %s", img.Status)
	}
	if len(storage.enabled) != 1 || storage.enabled[0] {
		t.Fatalf("主动审核判 review 必须禁用存储对象，实际 %v", storage.enabled)
	}

	if err := svc.HandleAuditCallback(ctx, auditBody(img.ObjectKey, "pass")); err != nil {
		t.Fatalf("回调不应报错: %v", err)
	}
	got, _ := repo.FindByID(ctx, img.ID)
	if got.Status != domain.StatusReviewing {
		t.Fatalf("迟到自动 pass 回调不得把 review 翻回 pass，实际 %s", got.Status)
	}

	// 2. 人工放行可以把 review 推到 pass，且解禁存储对象。
	if _, err := svc.ApproveAudit(ctx, img.ID); err != nil {
		t.Fatalf("人工放行失败: %v", err)
	}
	got, _ = repo.FindByID(ctx, img.ID)
	if got.Status != domain.StatusPass {
		t.Fatalf("人工放行后应为 pass，实际 %s", got.Status)
	}
	if len(storage.enabled) != 2 || !storage.enabled[1] {
		t.Fatalf("人工放行应解禁对象，实际 %v", storage.enabled)
	}

	// 3. pass 状态下，自动回调不得降回 pending，但可以升级到 review 并禁用对象。
	if err := svc.HandleAuditCallback(ctx, auditBody(img.ObjectKey, "pending")); err != nil {
		t.Fatalf("pending 回调不应报错: %v", err)
	}
	got, _ = repo.FindByID(ctx, img.ID)
	if got.Status != domain.StatusPass {
		t.Fatalf("自动回调不得把 pass 降回 pending，实际 %s", got.Status)
	}

	if err := svc.HandleAuditCallback(ctx, auditBody(img.ObjectKey, "review")); err != nil {
		t.Fatalf("review 回调不应报错: %v", err)
	}
	got, _ = repo.FindByID(ctx, img.ID)
	if got.Status != domain.StatusReviewing {
		t.Fatalf("pass 允许升级到 review，实际 %s", got.Status)
	}
	if len(storage.enabled) != 3 || storage.enabled[2] {
		t.Fatalf("回调判 review 必须禁用对象，实际 %v", storage.enabled)
	}
}

// TestSweepAuditTimeout_只扫Pending且幂等 钉住超时扫描不会反复扫 review 并重复调 SetEnabled（I）。
func TestSweepAuditTimeout_只扫Pending且幂等(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	storage := &censorStorage{err: context.DeadlineExceeded}
	svc, _ := newCensoredService(storage)
	_ = createAndConfirm(t, svc)

	moved1, err := svc.SweepAuditTimeout(ctx, futureUnix())
	if err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	if moved1 != 1 {
		t.Fatalf("首次扫描应处理 1 条 pending，实际 %d", moved1)
	}
	if len(storage.enabled) != 1 || storage.enabled[0] {
		t.Fatalf("首次转人工应调用一次 SetEnabled(false)，实际 %v", storage.enabled)
	}

	// 第二次扫描：图已在 review，不应再被扫描或再次调 SetEnabled。
	moved2, err := svc.SweepAuditTimeout(ctx, futureUnix())
	if err != nil {
		t.Fatalf("第二次扫描失败: %v", err)
	}
	if moved2 != 0 {
		t.Fatalf("第二次扫描应幂等返回 0，实际 %d", moved2)
	}
	if len(storage.enabled) != 1 {
		t.Fatalf("第二次扫描不应再调用 SetEnabled，实际调用次数 %d", len(storage.enabled))
	}
}

type orderCheckStorage struct {
	censorStorage
	onCensor func()
}

func (s *orderCheckStorage) Censor(ctx context.Context, bucket, key string) (string, error) {
	if s.onCensor != nil {
		s.onCensor()
	}
	return s.censorStorage.Censor(ctx, bucket, key)
}

// TestPersist_审核先于TaskReady落盘 钉住修复 persist 竞态（J）。
func TestPersist_审核先于TaskReady落盘(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.AuditEnabled = true
	cfg.AuditGateEnabled = true

	repo := apptest.NewRepo()
	tasks := apptest.NewTaskStore()

	var taskID uint64
	var statusDuringCensor domain.TaskStatus
	storage := &orderCheckStorage{
		censorStorage: censorStorage{suggestion: "pass"},
	}
	storage.onCensor = func() {
		task, err := tasks.Get(ctx, taskID)
		if err != nil || task == nil {
			t.Errorf("Censor 期间应能查到任务: err=%v", err)
			return
		}
		statusDuringCensor = task.Status
	}

	svc := app.New(repo, tasks, apptest.NewAuditStore(), storage,
		&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })

	created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	taskID = created.Task.ID.Uint64()

	confirmed, err := svc.ConfirmByUser(ctx, taskID, 1, created.Task.ObjectKey)
	if err != nil {
		t.Fatalf("确认上传失败: %v", err)
	}
	if statusDuringCensor != domain.TaskPending {
		t.Fatalf("Censor 执行期间任务必须仍为 pending（防止轮询提前拿到 ready+pending），实际 %s", statusDuringCensor)
	}
	if confirmed.Task.Status != domain.TaskReady || confirmed.Snapshot.Status != domain.TaskReady {
		t.Fatalf("确认完成后任务应为 ready，实际 task=%s snap=%s", confirmed.Task.Status, confirmed.Snapshot.Status)
	}
	if confirmed.Snapshot.AuditStatus != domain.StatusPass || confirmed.Snapshot.URL == "" {
		t.Fatalf("审核通过后快照应含 pass 与非空 URL，实际 %+v", confirmed.Snapshot)
	}
}

// TestUploadSnapshot_遵循AuditGateEnabled与PrivateRead签名 钉住统一快照与派生器（L）。
func TestUploadSnapshot_遵循AuditGateEnabled与PrivateRead签名(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.Uri = "cdn.example.com"
	cfg.AuditEnabled = true
	cfg.AuditGateEnabled = true
	cfg.PrivateRead = true

	policy := &spyDisplayPolicy{}
	display := imagedisplay.New(func() imagedisplay.Config {
		return imagedisplay.ConfigFrom(conf.QiNiu{
			Uri:              cfg.Uri,
			Prefix:           cfg.Prefix,
			PrivateRead:      cfg.PrivateRead,
			AuditEnabled:     cfg.AuditEnabled,
			AuditGateEnabled: cfg.AuditGateEnabled,
		})
	}, policy)

	storage := &censorStorage{err: context.DeadlineExceeded}
	repo := apptest.NewRepo()
	svc := app.New(repo, apptest.NewTaskStore(), apptest.NewAuditStore(), storage,
		&apptest.IDs{}, apptest.Clock{}, nil, func() domain.Config { return cfg })
	svc.SetDisplay(display)

	// 1. 闸门开启 + pending：快照 URL 必须为空。
	created, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	confirmed, err := svc.ConfirmByUser(ctx, created.Task.ID.Uint64(), 1, created.Task.ObjectKey)
	if err != nil {
		t.Fatalf("确认上传失败: %v", err)
	}
	if confirmed.Snapshot.URL != "" {
		t.Fatalf("AuditGateEnabled=true 且 pending 时 URL 应为空，实际 %q", confirmed.Snapshot.URL)
	}

	// 2. 关掉 AuditGateEnabled：秒传命中 pending 图应返回签名后的 URL。
	cfg.AuditGateEnabled = false
	hit, err := svc.CreateTask(ctx, 1, "a.png", 1, "image/png", "hash-1", nil)
	if err != nil {
		t.Fatalf("秒传失败: %v", err)
	}
	if !hit.SkipUpload || hit.Snapshot == nil {
		t.Fatalf("应命中秒传并返回快照: %+v", hit)
	}
	// ObjectURL 在 apptest.Storage 里是 https://example.com/...，这里测试直接把图行 URL 设成同域地址再验签名。
	img, _ := repo.FindByID(ctx, confirmed.Image.ID)
	img.URL = "https://cdn.example.com/" + img.ObjectKey
	// 更新后通过 GetStatus 验证 PrivateRead 签名。
	cfg.AuditGateEnabled = true
	if _, err := svc.ApproveAudit(ctx, img.ID); err != nil {
		t.Fatalf("放行失败: %v", err)
	}
	// 直接造一条同域图验证 PrivateRead 签名通过 imagedisplay 生效。
	cfg.Uri = "example.com"
	status, err := svc.GetStatus(ctx, created.Task.ID.Uint64(), 1)
	if err != nil {
		t.Fatalf("查状态失败: %v", err)
	}
	if !strings.Contains(status.Snapshot.URL, "?token=signed") {
		t.Fatalf("PrivateRead=true 时上传快照 URL 必须经过 imagedisplay 签名，实际 %q", status.Snapshot.URL)
	}
}

// TestProbeImageStyles_归一化裸域名与私有读签名 钉住 style_probe 复用 imagedisplay.ConfigFrom（M）。
func TestProbeImageStyles_归一化裸域名与私有读签名(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := purposeCfg()
	cfg.Uri = "cdn.example.com/" // 裸域名 + 尾斜杠
	cfg.StyleCover = "cover-s"
	cfg.PrivateRead = true

	policy := &spyDisplayPolicy{}
	display := imagedisplay.New(func() imagedisplay.Config {
		return imagedisplay.ConfigFrom(conf.QiNiu{
			Uri:             cfg.Uri,
			Prefix:          cfg.Prefix,
			ImageStyleCover: cfg.StyleCover,
			PrivateRead:     cfg.PrivateRead,
		})
	}, policy)

	svc := apptest.NewService(cfg)
	svc.SetDisplay(display)

	report, err := svc.ProbeImageStyles(ctx, "myblogx/images/20261130/hash1")
	if err != nil {
		t.Fatalf("探活失败: %v", err)
	}
	if len(report.Items) != 5 {
		t.Fatalf("应探测 5 档（原图+4样式），实际 %d", len(report.Items))
	}
	if !strings.HasPrefix(report.Items[0].URL, "https://cdn.example.com/") || !strings.Contains(report.Items[0].URL, "?token=signed") {
		t.Fatalf("原图探活地址应归一化并带私有签名，实际 %q", report.Items[0].URL)
	}
	if !strings.Contains(report.Items[1].URL, "hash1-cover-s?token=signed") {
		t.Fatalf("cover 样式探活地址应含样式后缀并签名，实际 %q", report.Items[1].URL)
	}
}
