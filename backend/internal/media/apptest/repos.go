// Package apptest 提供媒体模块的内存替身，供用例测试与路由表测试使用。
package apptest

import (
	"context"
	"myblogx/internal/kernel/ctype"
	"net/http"
	"sync"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/media/app"
	"myblogx/internal/media/domain"
)

// Repo 是内存图片仓储。
type Repo struct {
	mu     sync.Mutex
	byID   map[domain.ImageID]domain.Image
	byHash map[string]domain.ImageID
	next   uint64

	// onDeleteWithRefs 在 DeleteWithRefs 删掉图片行之后调用。
	//
	// 生产实现把"删账本行 + 硬删图片行"放在同一个事务里；内存替身里
	// 账本在 OrphanStore 上，所以用它把两边串起来，避免假件比真实现
	// 更宽松（例如删了行却留下账本行）。
	onDeleteWithRefs func([]domain.ImageID)
}

// NewRepo 构造。
func NewRepo() *Repo {
	return &Repo{byID: map[domain.ImageID]domain.Image{}, byHash: map[string]domain.ImageID{}}
}

// FindByHash 实现 domain.Repository。
func (r *Repo) FindByHash(_ context.Context, hash string) (domain.Image, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byHash[hash]
	if !ok {
		return domain.Image{}, false, nil
	}
	return r.byID[id], true, nil
}

// FindByObjectKey 实现 domain.Repository。
func (r *Repo) FindByObjectKey(_ context.Context, key string) (domain.Image, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, img := range r.byID {
		if img.ObjectKey == key {
			return img, true, nil
		}
	}
	return domain.Image{}, false, nil
}

// FindByID 实现 domain.Repository。
func (r *Repo) FindByID(_ context.Context, id domain.ImageID) (domain.Image, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byID[id], nil
}

// FindByIDs 实现 domain.Repository。
func (r *Repo) FindByIDs(_ context.Context, ids []domain.ImageID) ([]domain.Image, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Image, 0, len(ids))
	for _, id := range ids {
		if img, ok := r.byID[id]; ok {
			out = append(out, img)
		}
	}
	return out, nil
}

// Create 实现 domain.Repository。
func (r *Repo) Create(_ context.Context, img *domain.Image) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	img.ID = ctype.NewID(r.next)
	r.byID[img.ID] = *img
	r.byHash[img.Hash] = img.ID
	return nil
}

// UpdateStatus 实现 domain.Repository。
func (r *Repo) UpdateStatus(_ context.Context, id domain.ImageID, status domain.Status) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	img := r.byID[id]
	img.Status = status
	r.byID[id] = img
	return nil
}

// CompareAndUpdateStatus 实现 domain.Repository（原子 CAS）。
func (r *Repo) CompareAndUpdateStatus(_ context.Context, id domain.ImageID, from, to domain.Status) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	img, ok := r.byID[id]
	if !ok || img.Status != from {
		return false, nil
	}
	img.Status = to
	r.byID[id] = img
	return true, nil
}

// List 实现 domain.Repository（按状态与时间上限筛选，贴近真实 MySQL 行为）。
func (r *Repo) List(_ context.Context, q domain.Query) ([]domain.Image, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	allowed := map[domain.Status]bool{}
	if len(q.Statuses) > 0 {
		for _, s := range q.Statuses {
			allowed[s] = true
		}
	} else if q.Status != nil {
		allowed[*q.Status] = true
	}
	out := make([]domain.Image, 0, len(r.byID))
	for _, img := range r.byID {
		if len(allowed) > 0 && !allowed[img.Status] {
			continue
		}
		if q.StartAt != nil && img.CreatedAt.Before(*q.StartAt) {
			continue
		}
		if q.EndAt != nil && !img.CreatedAt.Before(*q.EndAt) {
			continue
		}
		out = append(out, img)
	}
	return out, int64(len(out)), nil
}

// SoftDeleteMany 实现 domain.Repository。
func (r *Repo) SoftDeleteMany(_ context.Context, ids []domain.ImageID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		delete(r.byID, id)
	}
	return nil
}

// DeleteWithRefs 实现 domain.Repository。
func (r *Repo) DeleteWithRefs(ctx context.Context, ids []domain.ImageID) error {
	if err := r.SoftDeleteMany(ctx, ids); err != nil {
		return err
	}
	if r.onDeleteWithRefs != nil {
		r.onDeleteWithRefs(ids)
	}
	return nil
}

// Has 判断图片行是否还在。用例用它断言"行删没删"，而不需要看内部 map。
func (r *Repo) Has(id domain.ImageID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.byID[id]
	return ok
}

// TaskStore 是内存任务缓存。
type TaskStore struct{ byID map[uint64]*domain.Task }

// NewTaskStore 构造。
func NewTaskStore() *TaskStore { return &TaskStore{byID: map[uint64]*domain.Task{}} }

// Save 实现 domain.TaskStore。
func (s *TaskStore) Save(_ context.Context, task *domain.Task, _ time.Duration) error {
	copied := *task
	s.byID[task.ID.Uint64()] = &copied
	return nil
}

// Get 实现 domain.TaskStore。
func (s *TaskStore) Get(_ context.Context, id uint64) (*domain.Task, error) {
	task, ok := s.byID[id]
	if !ok {
		return nil, nil
	}
	copied := *task
	return &copied, nil
}

// GetIDByObjectKey 实现 domain.TaskStore。
func (s *TaskStore) GetIDByObjectKey(_ context.Context, key string) (uint64, error) {
	for id, task := range s.byID {
		if task.ObjectKey == key {
			return id, nil
		}
	}
	return 0, nil
}

// Lock 实现 domain.TaskStore（测试里永远加锁成功）。
func (s *TaskStore) Lock(_ context.Context, _ uint64, _ time.Duration) (func(), bool, error) {
	return func() {}, true, nil
}

// AuditStore 是内存审核暂存（与生产 Redis Lua 同口径：block > review > pass 取最严）。
type AuditStore struct {
	mu    sync.Mutex
	byKey map[string]string
}

// NewAuditStore 构造。
func NewAuditStore() *AuditStore { return &AuditStore{byKey: map[string]string{}} }

func auditStatusRank(status string) int {
	switch status {
	case "pass":
		return 1
	case "review":
		return 2
	case "block":
		return 3
	default:
		return 0
	}
}

// Store 实现 domain.AuditStore（严格按严重度格升级，不降级覆盖）。
func (s *AuditStore) Store(_ context.Context, key, status string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.byKey[key]; ok && auditStatusRank(status) <= auditStatusRank(cur) {
		return nil
	}
	s.byKey[key] = status
	return nil
}

// Consume 实现 domain.AuditStore。
func (s *AuditStore) Consume(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byKey[key]
	delete(s.byKey, key)
	return v, ok, nil
}

// Storage 是无副作用的对象存储替身。
type Storage struct{}

// Token 实现 domain.ObjectStorage。
func (Storage) Token(p domain.Policy) (domain.Token, error) {
	return domain.Token{Token: "token", Bucket: p.Bucket, ObjectKey: p.ObjectKey, ExpireAt: p.ExpireAt}, nil
}

// VerifyCallback 实现 domain.ObjectStorage。
func (Storage) VerifyCallback(_ *http.Request) (bool, error) { return true, nil }

// Stat 实现 domain.ObjectStorage。
func (Storage) Stat(_, _ string) (domain.ObjectInfo, error) {
	return domain.ObjectInfo{Hash: "hash", Size: 1}, nil
}

// Delete 实现 domain.ObjectStorage。
func (Storage) Delete(_, _ string) error { return nil }

// ImageInfo 实现 domain.ObjectStorage。
func (Storage) ImageInfo(_ string) (domain.ImageInfo, error) {
	return domain.ImageInfo{Format: "png", Width: 10, Height: 10, Size: 1}, nil
}

// ObjectURL 实现 domain.ObjectStorage。
func (Storage) ObjectURL(key string) string { return "https://example.com/" + key }

// Censor 实现 domain.ObjectStorage：默认"审核通道不可用"。
//
// 为什么默认失败而不是默认 pass：大多数用例关心的是上传/确认主链路，
// 若审核默认通过，`initialStatus` 的那条"新图默认待审核"就被悄悄绕过了。
// 默认失败既贴近"没配审核"的真实环境，也让"图停在待审核"成为可观察的基线。
// 需要审核给出结论的用例自己覆盖这个方法。
func (Storage) Censor(_ context.Context, _, _ string) (string, error) {
	return "", apperr.New(apperr.CodeImageAuditInvalid)
}

// SetEnabled 实现 domain.ObjectStorage（测试里不关心存储侧开关）。
func (Storage) SetEnabled(_ context.Context, _, _ string, _ bool) error { return nil }

// Probe 实现 domain.ObjectStorage：测试里不需要真实网络，固定返回 200。
func (Storage) Probe(_ context.Context, rawURL string) domain.ProbeResult {
	if rawURL == "" {
		return domain.ProbeResult{Error: "地址为空"}
	}
	return domain.ProbeResult{Status: 200, Size: 1024}
}

// IDs 是递增 ID 生成器。
type IDs struct{ n uint64 }

// NextImageID 实现 domain.IDGenerator。
func (i *IDs) NextImageID() domain.ImageID { i.n++; return ctype.NewID(i.n) }

// NextTaskID 实现 domain.IDGenerator。
func (i *IDs) NextTaskID() uint64 { i.n++; return i.n }

// Clock 是固定时钟。
type Clock struct{}

// Now 实现 domain.Clock。
func (Clock) Now() time.Time { return time.Unix(1700000000, 0) }

// NewService 组装一个可用的内存服务。
//
// 配置包成函数是为了对齐生产装配：媒体服务每次用时现读配置，
// 后台改完立即生效。测试里这个函数始终返回同一份值。
func NewService(cfg domain.Config) *app.Service {
	return app.New(NewRepo(), NewTaskStore(), NewAuditStore(), Storage{}, &IDs{}, Clock{}, nil,
		func() domain.Config { return cfg })
}

// NewDefaultService 用空配置组装服务（路由表测试用）。
func NewDefaultService() *app.Service { return NewService(domain.Config{}) }
