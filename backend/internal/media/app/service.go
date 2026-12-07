// Package app 是媒体（图片）模块的用例层。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"myblogx/internal/kernel/ctype"
	"net/http"
	"strings"
	"time"

	"myblogx/internal/apperr"
	"myblogx/internal/media/domain"
	"myblogx/internal/platform/imagedisplay"
)

const (
	// uploadTaskTTLBuffer 任务缓存比凭证多留一段时间，避免凭证还有效任务先过期。
	uploadTaskTTLBuffer = 10 * time.Minute
	// finalizedKeepAlive 已完成/失败任务的缓存保留时长。
	finalizedKeepAlive = 24 * time.Hour
	// auditStatusTTL 审核结论暂存时长。
	auditStatusTTL = 24 * time.Hour
)

// UploadSnapshot 是上传链路（秒传命中 / 手动确认 / 回调确认 / 轮询状态）的统一对外快照。
//
// 审核闸门（AuditEnabled && AuditGateEnabled）与私有空间签名（imagedisplay）
// 只在这里计算一次；HTTP 适配器只做机械字段映射。
type UploadSnapshot struct {
	UploadID    ctype.ID
	ImageID     ctype.ID
	Status      domain.TaskStatus
	AuditStatus domain.Status
	URL         string
	Hash        string
	ErrorMsg    string
}

// CreateResult 是创建上传任务的结果。
type CreateResult struct {
	SkipUpload bool
	Task       *domain.Task
	Token      *domain.Token
	Image      *domain.Image
	Snapshot   *UploadSnapshot
	Region     string
	MaxSize    int64
}

// ConfirmResult 是确认/查询任务的结果。
type ConfirmResult struct {
	Task     *domain.Task
	Image    *domain.Image
	Snapshot UploadSnapshot
}

type uploadedMeta struct {
	Bucket string
	Hash   string
	Size   int64
}

type verifiedImage struct {
	TaskID             ctype.ID
	UserID             ctype.ID
	Bucket             string
	ObjectKey          string
	FileName           string
	Hash               string
	MimeType           string
	Size               int64
	Width              int
	Height             int
	ShouldDeleteUpload bool
}

// Service 是媒体应用服务。
type Service struct {
	repo    domain.Repository
	tasks   domain.TaskStore
	audits  domain.AuditStore
	storage domain.ObjectStorage
	ids     domain.IDGenerator
	clock   domain.Clock
	logger  domain.Logger
	cfg     func() domain.Config
	// violations 是"判定违规 → 违规计分"的上报口（ADR-0035），可为 nil。
	violations ViolationRecorder
	// display 是图片展示派生器（ADR-0034），用于私有读签名与地址归一化；可为 nil。
	display *imagedisplay.Resolver
}

// SetDisplay 注入图片展示派生器。
func (s *Service) SetDisplay(display *imagedisplay.Resolver) {
	s.display = display
}

// buildSnapshot 把任务与图片收成统一的对外上传快照。
func (s *Service) buildSnapshot(ctx context.Context, task *domain.Task, img *domain.Image) UploadSnapshot {
	snap := UploadSnapshot{}
	if task != nil {
		snap.UploadID = task.ID
		snap.Status = task.Status
		snap.Hash = task.Hash
		snap.ErrorMsg = task.ErrorMsg
	} else if img != nil {
		// 秒传命中：没有真正建任务，任务等价于 ready。
		snap.Status = domain.TaskReady
	}
	if img != nil {
		snap.ImageID = img.ID
		snap.AuditStatus = img.Status
		snap.URL = s.resolveUploadURL(ctx, img)
		if snap.Hash == "" {
			snap.Hash = img.Hash
		}
	}
	return snap
}

// resolveUploadURL 按审核闸门与展示派生器（含私有读签名）计算上传响应里的可见地址。
func (s *Service) resolveUploadURL(ctx context.Context, img *domain.Image) string {
	if img == nil {
		return ""
	}
	raw := strings.TrimSpace(img.URL)
	if raw == "" {
		return ""
	}
	if s.cfg().GateActive() {
		if !img.Status.Displayable() {
			return ""
		}
	} else if !img.Status.Attachable() {
		return ""
	}
	if s.display == nil {
		return raw
	}
	out := imagedisplay.MustResolve(ctx, s.display,
		imagedisplay.Viewer{IsAdmin: true},
		[]imagedisplay.Item{{URL: raw}})
	return out[0]
}

// New 构造媒体服务。
func New(
	repo domain.Repository,
	tasks domain.TaskStore,
	audits domain.AuditStore,
	storage domain.ObjectStorage,
	ids domain.IDGenerator,
	clock domain.Clock,
	logger domain.Logger,
	cfg func() domain.Config,
) *Service {
	if repo == nil {
		panic("media/app: 图片仓储未注入")
	}
	if tasks == nil {
		panic("media/app: 任务缓存未注入")
	}
	if storage == nil {
		panic("media/app: 对象存储未注入")
	}
	if ids == nil {
		panic("media/app: ID 生成器未注入")
	}
	if cfg == nil {
		panic("media/app: 配置未注入")
	}
	return &Service{repo: repo, tasks: tasks, audits: audits, storage: storage, ids: ids, clock: clock, logger: logger, cfg: cfg}
}

// CreateTask 创建直传上传任务；相同哈希直接秒传。
//
// purpose 是请求里声明的用途字面量（cover / avatar）的指针：nil 表示请求体
// 没带该字段（例如私信发图是任意比例照片），这类任务不记录目标比例、确认时
// 不做比例约束；一旦带了字段就必须合法（含空串），非法直接按明确错误码拒绝，
// 不静默当作 cover。请求体与领域规则的边界放在这里一处，适配器只负责转发。
func (s *Service) CreateTask(ctx context.Context, userID uint64, fileName string, size int64, mimeType, hash string, purpose *string) (*CreateResult, error) {
	q := s.cfg()
	if !q.Enabled || q.Bucket == "" || q.SizeMB <= 0 || q.ExpirySeconds <= 0 {
		return nil, apperr.New(apperr.CodeImageUploadDisabled)
	}

	var declaredPurpose domain.Purpose
	var targetRatio domain.Ratio
	if purpose != nil {
		parsed, ok := domain.ParsePurpose(*purpose)
		if !ok {
			return nil, apperr.New(apperr.CodeImagePurposeInvalid)
		}
		ratio, ok := parsed.TargetRatio()
		if !ok {
			return nil, apperr.New(apperr.CodeImagePurposeInvalid)
		}
		declaredPurpose = parsed
		targetRatio = ratio
	}

	hash = strings.TrimSpace(hash)
	maxSize := q.MaxSize()
	suffix := imageSuffix(fileName)

	if size <= 0 {
		return nil, apperr.New(apperr.CodeImageInvalid)
	}
	if hash == "" {
		return nil, apperr.New(apperr.CodeImageInvalid)
	}
	if size > maxSize {
		return nil, apperr.New(apperr.CodeImageTooLarge)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return nil, apperr.New(apperr.CodeImageInvalid)
	}
	if !whitelistContains(q.Whitelist, suffix) {
		return nil, apperr.New(apperr.CodeImageInvalid)
	}

	if image, ok, err := s.repo.FindByHash(ctx, hash); err != nil {
		return nil, err
	} else if ok {
		snap := s.buildSnapshot(ctx, nil, &image)
		return &CreateResult{SkipUpload: true, Image: &image, Snapshot: &snap, Region: q.Region, MaxSize: maxSize}, nil
	}

	now := s.clock.Now()
	task := &domain.Task{
		ID:           ctype.NewID(s.ids.NextTaskID()),
		UserID:       ctype.NewID(userID),
		Provider:     domain.ProviderQiniu,
		Status:       domain.TaskPending,
		Bucket:       q.Bucket,
		ObjectKey:    buildObjectKey(q.Prefix, hash, now),
		OriginalName: fileName,
		DeclaredMime: mimeType,
		DeclaredSize: size,
		Hash:         hash,
		Purpose:      declaredPurpose,
		TargetRatio:  targetRatio,
		ExpiresAt:    now.Add(time.Duration(q.ExpirySeconds) * time.Second),
	}

	token, err := s.storage.Token(domain.Policy{
		Bucket:      q.Bucket,
		ObjectKey:   task.ObjectKey,
		CallbackURL: q.CallbackURL,
		ExpireAt:    task.ExpiresAt,
		MaxSize:     maxSize,
		EndUser:     fmt.Sprintf("%d", userID),
	})
	if err != nil {
		return nil, err
	}
	if err := s.tasks.Save(ctx, task, taskPendingTTL(task.ExpiresAt)); err != nil {
		return nil, err
	}
	return &CreateResult{Task: task, Token: &token, Region: q.Region, MaxSize: maxSize}, nil
}

// ConfirmByUser 用户手动确认上传完成。
func (s *Service) ConfirmByUser(ctx context.Context, taskID, userID uint64, objectKey string) (*ConfirmResult, error) {
	return s.confirm(ctx, taskID, nil, func(task *domain.Task) error {
		if task.UserID.Uint64() != userID {
			return apperr.New(apperr.CodeImageTaskNotFound)
		}
		if objectKey != "" && task.ObjectKey != objectKey {
			return apperr.New(apperr.CodeImageMismatch)
		}
		return nil
	})
}

// ConfirmByCallback 七牛回调确认上传。
func (s *Service) ConfirmByCallback(ctx context.Context, objectKey, bucket, hash string, size int64) (*ConfirmResult, error) {
	taskID, err := s.tasks.GetIDByObjectKey(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	return s.confirm(ctx, taskID, &uploadedMeta{Bucket: bucket, Hash: hash, Size: size}, func(task *domain.Task) error {
		if task.ObjectKey != objectKey {
			return apperr.New(apperr.CodeImageTaskNotFound)
		}
		return nil
	})
}

// GetStatus 查询任务状态（前端轮询）。
func (s *Service) GetStatus(ctx context.Context, taskID, userID uint64) (*ConfirmResult, error) {
	task, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task.UserID.Uint64() != userID {
		return nil, apperr.New(apperr.CodeImageTaskNotFound)
	}
	result := &ConfirmResult{Task: task}
	if task.ImageID != nil {
		// 必须以图行里的**当前**审核状态为准（ADR-0034 决策 12）。
		image, err := s.repo.FindByID(ctx, ctype.NewID((*task.ImageID).Uint64()))
		if err == nil {
			result.Image = &image
		}
	}
	result.Snapshot = s.buildSnapshot(ctx, task, result.Image)
	return result, nil
}

// confirm 统一确认流程：加锁 → 校验对象 → 入库 → 回写任务。
func (s *Service) confirm(ctx context.Context, taskID uint64, meta *uploadedMeta, validate func(*domain.Task) error) (*ConfirmResult, error) {
	unlock, locked, err := s.tasks.Lock(ctx, taskID, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if locked && unlock != nil {
		defer unlock()
	}

	task, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if validate != nil {
		if err := validate(task); err != nil {
			return nil, err
		}
	}
	if task.Status == domain.TaskReady && task.ImageID != nil {
		image, err := s.repo.FindByID(ctx, ctype.NewID((*task.ImageID).Uint64()))
		if err != nil {
			return nil, err
		}
		return &ConfirmResult{Task: task, Image: &image, Snapshot: s.buildSnapshot(ctx, task, &image)}, nil
	}
	if task.Status == domain.TaskFailed {
		return nil, apperr.New(apperr.CodeImageTaskFailed)
	}
	if !locked {
		return nil, apperr.New(apperr.CodeImageTaskProcessing)
	}

	verified, err := s.verify(ctx, task, meta)
	if err != nil {
		task.Status = domain.TaskFailed
		task.ErrorMsg = err.Error()
		if saveErr := s.tasks.Save(ctx, task, finalizedKeepAlive); saveErr != nil && s.logger != nil {
			s.logger.Warnf("保存失败的上传任务状态失败: task=%s err=%v", task.ID, saveErr)
		}
		return nil, err
	}

	result, err := s.persist(ctx, task, verified)
	if err != nil {
		return nil, err
	}
	if verified.ShouldDeleteUpload {
		if delErr := s.storage.Delete(task.Bucket, task.ObjectKey); delErr != nil && s.logger != nil {
			s.logger.Warnf("删除重复上传对象失败: key=%s err=%v", task.ObjectKey, delErr)
		}
	}
	return result, nil
}

// verify 校验对象存储上的真实文件。
func (s *Service) verify(ctx context.Context, task *domain.Task, meta *uploadedMeta) (*verifiedImage, error) {
	var objectHash string
	var objectSize int64
	if meta != nil {
		if meta.Bucket != "" && meta.Bucket != task.Bucket {
			return nil, apperr.New(apperr.CodeImageMismatch)
		}
		objectHash = meta.Hash
		objectSize = meta.Size
	}
	if objectHash == "" || objectSize <= 0 {
		info, err := s.storage.Stat(task.Bucket, task.ObjectKey)
		if err != nil {
			return nil, err
		}
		objectHash = info.Hash
		objectSize = info.Size
	}
	if objectHash == "" {
		return nil, apperr.New(apperr.CodeImageMismatch)
	}
	if task.Hash != "" && task.Hash != objectHash {
		return nil, apperr.New(apperr.CodeImageMismatch)
	}
	if task.DeclaredSize > 0 && objectSize != task.DeclaredSize {
		return nil, apperr.New(apperr.CodeImageMismatch)
	}

	imageInfo, err := s.storage.ImageInfo(task.ObjectKey)
	if err != nil {
		// 对外只回 apperr 的中文文案（"读取图片信息失败…"），排查需要的原因
		// （fop 与字节两条通道各自为什么失败）只能落在这里 —— 任务上的
		// ErrorMsg 存的是文案，不存 cause，2026-11-26 那次事故就靠这条日志定位。
		if s.logger != nil {
			s.logger.Warnf("读取图片信息失败: task=%s key=%s err=%v", task.ID, task.ObjectKey, err)
		}
		return nil, err
	}
	format := strings.ToLower(strings.TrimSpace(imageInfo.Format))
	if !whitelistContains(s.cfg().Whitelist, format) {
		return nil, apperr.New(apperr.CodeImageInvalid)
	}
	// 比例校验与格式/尺寸同在一条 verify 链：回调与手动确认都经过这里，
	// 不会有一套校验跑在另一条路径上。未声明用途的任务没有目标比例，
	// 跳过本步（私信发图是任意比例照片，不能被封面规则误判）。
	if task.TargetRatio != (domain.Ratio{}) && !task.TargetRatio.Matches(imageInfo.Width, imageInfo.Height) {
		return nil, apperr.New(apperr.CodeImageRatioMismatch)
	}

	return &verifiedImage{
		TaskID:    task.ID,
		UserID:    task.UserID,
		Bucket:    task.Bucket,
		ObjectKey: task.ObjectKey,
		FileName:  task.OriginalName,
		Hash:      objectHash,
		MimeType:  chooseMime(task.DeclaredMime, formatToMime(format)),
		Size:      objectSize,
		Width:     imageInfo.Width,
		Height:    imageInfo.Height,
	}, nil
}

// initialStatus 返回新图片的初始状态。
//
// 这里是"合规闸门"的入口：审核开启时新图一律 pending（不可见），
// 只有审核给出 pass 才变可见。关掉审核等于恢复"上传即可见"的老行为。
func (s *Service) initialStatus() domain.Status {
	if s.cfg().AuditEnabled {
		return domain.StatusPending
	}
	return domain.StatusPass
}

// persist 落图片记录并回写任务状态。
func (s *Service) persist(ctx context.Context, task *domain.Task, verified *verifiedImage) (*ConfirmResult, error) {
	image, ok, err := s.repo.FindByHash(ctx, verified.Hash)
	if err != nil {
		return nil, err
	}
	if ok {
		verified.ShouldDeleteUpload = image.ObjectKey != verified.ObjectKey
	} else {
		created := domain.Image{
			UserID:    verified.UserID,
			Provider:  domain.ProviderQiniu,
			Bucket:    verified.Bucket,
			ObjectKey: verified.ObjectKey,
			FileName:  verified.FileName,
			URL:       s.storage.ObjectURL(verified.ObjectKey),
			MimeType:  verified.MimeType,
			Size:      verified.Size,
			Width:     verified.Width,
			Height:    verified.Height,
			Hash:      verified.Hash,
			// 审核关闭时保持老行为（入库即可见）；开启时入库为待审核，
			// 只有拿到 pass 结论才允许展示（ADR-0034）。
			Status: s.initialStatus(),
		}
		if err := s.repo.Create(ctx, &created); err != nil {
			// 并发下另一请求可能刚建好同哈希图片，重查一次。
			got, found, findErr := s.repo.FindByHash(ctx, verified.Hash)
			if findErr != nil || !found {
				return nil, err
			}
			created = got
			verified.ShouldDeleteUpload = created.ObjectKey != verified.ObjectKey
		}
		image = created
	}

	// 先让暂存回调与同步主动审核落地，再把任务标记为 ready 落进 Redis：
	// 否则前端在 1–3s 审核窗口内的轮询会拿到 ready + pending + 空 url 而提前停止。
	s.applyPendingAudit(ctx, &image)
	if image.Status == domain.StatusPending {
		if err := s.CensorNow(ctx, &image); err != nil && s.logger != nil {
			s.logger.Warnf("入库后主动审核未完成（图保持待审核）: image=%s err=%v", image.ID, err)
		}
	}

	now := s.clock.Now()
	task.Status = domain.TaskReady
	task.VerifiedMime = verified.MimeType
	task.VerifiedSize = verified.Size
	task.Width = verified.Width
	task.Height = verified.Height
	task.Hash = verified.Hash
	task.ConfirmedAt = &now
	imageID := image.ID
	task.ImageID = &imageID

	if err := s.tasks.Save(ctx, task, finalizedKeepAlive); err != nil && s.logger != nil {
		s.logger.Warnf("保存完成的上传任务状态失败: task=%s err=%v", task.ID, err)
	}

	return &ConfirmResult{Task: task, Image: &image, Snapshot: s.buildSnapshot(ctx, task, &image)}, nil
}

// applyPendingAudit 消费"审核回调先到"时暂存的结论。
func (s *Service) applyPendingAudit(ctx context.Context, image *domain.Image) {
	if s.audits == nil {
		return
	}
	name, found, err := s.audits.Consume(ctx, image.ObjectKey)
	if err != nil || !found {
		return
	}
	status := domain.StatusFromSuggestion(name)
	if _, err := s.applyTransition(ctx, image, status, domain.AuditSourcePendingCallback); err != nil && s.logger != nil {
		s.logger.Warnf("应用审核结果失败: image=%s err=%v", image.ID, err)
	}
}

// HandleAuditCallback 处理七牛内容审核回调。
func (s *Service) HandleAuditCallback(ctx context.Context, body []byte) error {
	objectKey, suggestion, err := parseAuditCallback(body)
	if err != nil {
		return apperr.New(apperr.CodeImageCallbackInvalid)
	}
	status := domain.StatusFromSuggestion(suggestion)
	if status == domain.StatusUnknown {
		return apperr.New(apperr.CodeImageAuditInvalid)
	}

	image, ok, err := s.repo.FindByObjectKey(ctx, objectKey)
	if err != nil {
		return err
	}
	if !ok {
		if s.audits == nil {
			return nil
		}
		if err := s.audits.Store(ctx, objectKey, status.String(), auditStatusTTL); err != nil {
			return err
		}
		// Dekker 写后回查：若 persist() 在首次未命中与 Store 之间完成了 Create + Consume，
		// 此处必定能看见已入库的图片行，立刻消费暂存键并经 CAS 推进，消除丢唤醒（INV-MEDIA-004）。
		latest, found, err := s.repo.FindByObjectKey(ctx, objectKey)
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		s.applyPendingAudit(ctx, &latest)
		_, err = s.applyTransition(ctx, &latest, status, domain.AuditSourceCallback)
		return err
	}
	_, err = s.applyTransition(ctx, &image, status, domain.AuditSourceCallback)
	return err
}

// applyTransition 是审核状态变更与存储副作用的唯一出口。
//
// 所有通道（暂存回调、七牛回调、主动审核、超时扫描、人工放行/驳回）全部走这里：
//   - 由 domain.Status.CanTransition 按严重度格与来源规则校验合法性；
//   - 先写库更新状态，再执行对应副作用（失败只记日志，不回滚状态）：
//     - block：上报违规计分 + 按开关删除对象；
//     - review：在存储侧禁用对象；
//     - manual pass：在存储侧解禁对象。
const maxStatusCASAttempts = 4

func (s *Service) applyTransition(ctx context.Context, image *domain.Image, next domain.Status, source domain.AuditSource) (bool, error) {
	if image == nil {
		return false, nil
	}
	updated := false
	for attempt := 0; attempt < maxStatusCASAttempts; attempt++ {
		if !image.Status.CanTransition(next, source) {
			return false, nil
		}
		ok, err := s.repo.CompareAndUpdateStatus(ctx, image.ID, image.Status, next)
		if err != nil {
			return false, err
		}
		if ok {
			image.Status = next
			updated = true
			break
		}
		// 并发下其他通道已推进状态：重读当前行并按严重度格重新判定，
		// 同时刷新 image.Status，避免调用方返回陈旧快照（如暴露已被 block 的 URL）。
		latest, err := s.repo.FindByID(ctx, image.ID)
		if err != nil {
			return false, err
		}
		image.Status = latest.Status
	}
	if !updated {
		return false, nil
	}

	switch next {
	case domain.StatusBlocked:
		// 判定违规先上报计分：删对象可能失败，但"这个人违规了"这件事已经成立。
		s.recordViolation(ctx, image)
		if s.cfg().AuditAutoDelete {
			if err := s.storage.Delete(image.Bucket, image.ObjectKey); err != nil && s.logger != nil {
				s.logger.Warnf("删除违规图对象失败（待重试）: image=%s key=%s source=%s err=%v",
					image.ID, image.ObjectKey, source, err)
			}
		}
	case domain.StatusReviewing:
		if err := s.storage.SetEnabled(ctx, image.Bucket, image.ObjectKey, false); err != nil && s.logger != nil {
			s.logger.Warnf("疑似图禁用对象失败（图已进人工队列）: image=%s key=%s source=%s err=%v",
				image.ID, image.ObjectKey, source, err)
		}
	case domain.StatusPass:
		if source == domain.AuditSourceManual {
			if err := s.storage.SetEnabled(ctx, image.Bucket, image.ObjectKey, true); err != nil && s.logger != nil {
				s.logger.Warnf("放行时解禁对象失败（图已标为通过）: image=%s key=%s err=%v",
					image.ID, image.ObjectKey, err)
			}
		}
	}
	return true, nil
}

// List 图片列表。
func (s *Service) List(ctx context.Context, q domain.Query) ([]domain.Image, int64, error) {
	return s.repo.List(ctx, q)
}

// Remove 批量删除图片：先删对象存储，再删引用与记录。
func (s *Service) Remove(ctx context.Context, ids []domain.ImageID) (int, error) {
	return removeImages(ctx, s.repo, s.storage, ids)
}

// removeImages 是"先删对象、确认成功才清账本并硬删行"的唯一实现。
//
// 单独抽出来是为了让维护命令（孤儿图真删）复用同一段删除顺序，
// 而不是另造一套：任何一处顺序写反都会留下"行没了对象还在"或
// "对象没了行还在"的半删状态。
func removeImages(ctx context.Context, repo domain.Repository, storage domain.ObjectStorage, ids []domain.ImageID) (int, error) {
	images, err := repo.FindByIDs(ctx, ids)
	if err != nil {
		return 0, err
	}
	if len(images) == 0 {
		return 0, apperr.New(apperr.CodeImageUnavailable)
	}
	for _, image := range images {
		// 先删存储对象。失败就整条返回：此时图片行、账本行都还没动，
		// 下次重试看到的仍是完整的一条，不会出现"本地行没了对象还在"。
		if err := storage.Delete(image.Bucket, image.ObjectKey); err != nil {
			return 0, apperr.Wrap(apperr.CodeImageDeleteFailed, err)
		}
	}
	// 对象确认删掉后才删引用账本与图片行（同一个事务）。
	if err := repo.DeleteWithRefs(ctx, ids); err != nil {
		return 0, err
	}
	return len(images), nil
}

// VerifyCallback 校验回调签名。
func (s *Service) VerifyCallback(req *http.Request) (bool, error) {
	return s.storage.VerifyCallback(req)
}

func buildObjectKey(prefix, hash string, now time.Time) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		prefix = "images"
	}
	return fmt.Sprintf("%s/images/%s/%s", prefix, now.Format("20060102"), hash)
}

func taskPendingTTL(expireAt time.Time) time.Duration {
	ttl := time.Until(expireAt) + uploadTaskTTLBuffer
	if ttl <= 0 {
		return time.Minute
	}
	return ttl
}

func imageSuffix(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx < 0 || idx == len(name)-1 {
		return ""
	}
	return strings.ToLower(name[idx+1:])
}

func whitelistContains(list []string, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, item := range list {
		if strings.ToLower(strings.TrimSpace(item)) == target {
			return true
		}
	}
	return false
}

func chooseMime(declared, fallback string) string {
	if strings.TrimSpace(declared) != "" {
		return declared
	}
	return fallback
}

func formatToMime(format string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "jpg" {
		format = "jpeg"
	}
	if format == "" {
		return ""
	}
	return "image/" + format
}

type auditPayload struct {
	InputKey   string          `json:"inputKey"`
	Key        string          `json:"key"`
	ObjectKey  string          `json:"objectKey"`
	Suggestion string          `json:"suggestion"`
	Result     auditResultL1   `json:"result"`
	Items      []auditCallback `json:"items"`
}

type auditCallback struct {
	Result auditResultL1 `json:"result"`
}

type auditResultL1 struct {
	Suggestion string        `json:"suggestion"`
	Result     auditResultL2 `json:"result"`
}

type auditResultL2 struct {
	Suggestion string `json:"suggestion"`
}

func parseAuditCallback(body []byte) (objectKey, suggestion string, err error) {
	var payload auditPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", "", err
	}
	pick := func(values ...string) string {
		for _, v := range values {
			if v != "" {
				return v
			}
		}
		return ""
	}
	objectKey = pick(payload.InputKey, payload.Key, payload.ObjectKey)
	if objectKey == "" {
		return "", "", fmt.Errorf("missing object key")
	}
	if len(payload.Items) > 0 {
		suggestion = pick(payload.Items[0].Result.Result.Suggestion, payload.Items[0].Result.Suggestion)
	}
	if suggestion == "" {
		suggestion = pick(payload.Result.Result.Suggestion, payload.Result.Suggestion, payload.Suggestion)
	}
	if suggestion == "" {
		return "", "", fmt.Errorf("missing suggestion")
	}
	return objectKey, suggestion, nil
}
