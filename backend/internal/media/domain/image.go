// Package domain 是媒体（图片）模块的领域层。
package domain

import (
	"context"
	"myblogx/internal/kernel/ctype"
	"net/http"
	"strings"
	"time"
)

// ImageID 是图片标识。
type ImageID = ctype.ID

// Status 是图片审核状态。
type Status uint

const (
	// StatusUnknown 未知。
	StatusUnknown Status = iota
	// StatusPass 审核通过，可对外展示。
	StatusPass
	// StatusDeleted 已删除。
	StatusDeleted
	// StatusOrphaned 无引用。
	StatusOrphaned
	// StatusReviewing 审核中。
	StatusReviewing
	// StatusBlocked 违规封禁（终局）：对象已被删除，同哈希永久拒收。
	StatusBlocked
	// StatusPending 待审核（新图入库的默认状态）。
	//
	// 为什么把它放在最后而不是插在中间：已有库行的 status 是数字，插入会改变
	// 既有取值的语义。新增值只加在末尾，历史数据不需要迁移。
	//
	// 语义上它和 StatusReviewing 都"不可展示"，区别在来源：Pending 是"还没有任何
	// 结论"，Reviewing 是"机审疑似、等人工"。分开是为了让后台能按队列处理，
	// 也让"待审超时堆积"这个告警只看 Pending 就够了。
	StatusPending
)

// String 返回状态短名（与旧契约一致）。
func (s Status) String() string {
	switch s {
	case StatusPass:
		return "pass"
	case StatusDeleted:
		return "deleted"
	case StatusOrphaned:
		return "orphaned"
	case StatusReviewing:
		return "review"
	case StatusBlocked:
		return "block"
	case StatusPending:
		return "pending"
	default:
		return "unknown"
	}
}

// Label 返回给运营看的中文短名（后台状态列用）。
//
// 与 String() 分开：String() 是契约里的机读短名（前端据此分支），
// Label 只出现在后台表格里，改文案不影响任何逻辑。
func (s Status) Label() string {
	switch s {
	case StatusPass:
		return "已通过"
	case StatusPending:
		return "待审核"
	case StatusReviewing:
		return "疑似违规"
	case StatusBlocked:
		return "违规"
	case StatusDeleted:
		return "已删除"
	case StatusOrphaned:
		return "无引用"
	default:
		return "未知"
	}
}

// Displayable 判断这个状态能否对外展示。
//
// 全站唯一的判据就这一处：只有 Pass 可以。闸门关掉时的放行由展示派生器决定，
// 不在这里开口子 —— 否则"关闸门"会变成悄悄放宽数据语义。
func (s Status) Displayable() bool { return s == StatusPass }

// Attachable 判断这张图能否被业务实体引用（设为封面、头像等）。
//
// 待审核与疑似放行是有意的：作者刚传完图就要能把它设成封面并提交文章，
// 否则一次审核延迟会连带把发布流程卡住。图片"能不能对外展示"由 Displayable
// 与展示派生器判定（ADR-0034），不在这里替读面做决定。
func (s Status) Attachable() bool {
	return s == StatusPass || s == StatusReviewing || s == StatusPending
}

// StatusFromSuggestion 把七牛审核建议映射成内部状态。
func StatusFromSuggestion(suggestion string) Status {
	switch strings.ToLower(strings.TrimSpace(suggestion)) {
	case "pass":
		return StatusPass
	case "review":
		return StatusReviewing
	case "block":
		return StatusBlocked
	case "deleted":
		return StatusDeleted
	case "orphaned":
		return StatusOrphaned
	case "pending":
		return StatusPending
	default:
		return StatusUnknown
	}
}

// Provider 是存储服务商。
type Provider string

// ProviderQiniu 七牛。
const ProviderQiniu Provider = "qiniu"

// TaskStatus 是上传任务状态。
type TaskStatus string

const (
	// TaskPending 待上传。
	TaskPending TaskStatus = "pending"
	// TaskReady 已完成。
	TaskReady TaskStatus = "ready"
	// TaskFailed 校验失败。
	TaskFailed TaskStatus = "failed"
)

// Image 是一张已验收的图片。
type Image struct {
	ID        ImageID
	CreatedAt time.Time
	UserID    ctype.ID
	Provider  Provider
	Bucket    string
	ObjectKey string
	FileName  string
	URL       string
	MimeType  string
	Size      int64
	Width     int
	Height    int
	Hash      string
	Status    Status
}

// Task 是一次直传上传任务。
type Task struct {
	ID           ctype.ID
	UserID       ctype.ID
	Provider     Provider
	Status       TaskStatus
	Bucket       string
	ObjectKey    string
	OriginalName string
	DeclaredMime string
	DeclaredSize int64
	VerifiedMime string
	VerifiedSize int64
	Width        int
	Height       int
	Hash         string
	ErrorMsg     string
	// Purpose 是创建任务时声明的用途（cover / avatar）。空表示未声明用途
	// （例如私信发图），这类任务不做比例约束。用途只属于上传任务（Redis），
	// 不进图片表：秒传命中的同一张图可能被复用于别的用途。
	Purpose Purpose
	// TargetRatio 是确认时校验真实图片比例的目标；由用途在设计常量里定，
	// 不进运行时配置。零值 = 无比例约束。
	TargetRatio Ratio
	ExpiresAt   time.Time
	ConfirmedAt *time.Time
	ImageID     *ctype.ID
}

// Policy 是一次上传的约束。
type Policy struct {
	Bucket      string
	ObjectKey   string
	CallbackURL string
	ExpireAt    time.Time
	MaxSize     int64
	EndUser     string
}

// Token 是签发出来的上传凭证。
type Token struct {
	Token     string
	Bucket    string
	ObjectKey string
	ExpireAt  time.Time
}

// ObjectInfo 是对象存储上的文件元信息。
type ObjectInfo struct {
	Hash string
	Size int64
}

// ImageInfo 是图片格式与尺寸。
type ImageInfo struct {
	Format string
	Width  int
	Height int
	Size   int64
}

// Config 是媒体的运行配置。
type Config struct {
	Enabled bool
	Bucket  string
	// Uri 是资源访问基址（与 storage.uri 一致），探活要拼完整地址。
	Uri           string
	Prefix        string
	Region        string
	SizeMB        int
	ExpirySeconds int
	CallbackURL   string
	Whitelist     []string

	// —— 图片展示样式（ADR-0034）——
	// 四档样式名留空表示该档用原图；分隔符必须与七牛控制台一致。
	StyleCover     string
	StyleAvatar    string
	StyleContent   string
	StyleChat      string
	StyleDelimiter string
	PrivateRead    bool
	DownloadExpiry int

	// —— 图片内容审核（ADR-0034）——
	AuditEnabled     bool
	AuditTimeout     int
	AuditAutoDelete  bool
	AuditGateEnabled bool
}

// MaxSize 返回字节上限。
func (c Config) MaxSize() int64 { return int64(c.SizeMB) * 1024 * 1024 }

// GateActive 返回审核闸门是否生效（与 imagedisplay.ConfigFrom 同一口径）。
//
// 审核总开关关掉时，"过没过审"这件事本身不存在；闸门开关单独关掉则是
// 审核链路故障时的紧急放行退路。两者同时为真才拦未过审图片。
func (c Config) GateActive() bool { return c.AuditEnabled && c.AuditGateEnabled }

// Query 是图片列表查询。
type Query struct {
	Page  int
	Limit int
	Key   string
	// Statuses 是**多状态**筛选（待审队列要同时看 pending 与 review）。
	// 非空时优先于 Status。
	Statuses []Status
	// StartAt / EndAt 是创建时间范围（nil 表示不限）。后台按日期翻旧图用。
	StartAt *time.Time
	EndAt   *time.Time
	// Status 按审核状态筛选（nil 表示不筛）。
	//
	// 后台最常用的两个筛法是"待审核 + 疑似"（待审队列）与"违规"（复核），
	// 没有它运营只能翻页找。
	Status *Status
}

// Normalize 收敛分页（默认 10、上限 100）。
func (q Query) Normalize() Query {
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 10
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	return q
}

// Offset 返回偏移量。
func (q Query) Offset() int { n := q.Normalize(); return (n.Page - 1) * n.Limit }

// Repository 是图片持久化端口。
type Repository interface {
	FindByHash(ctx context.Context, hash string) (Image, bool, error)
	FindByObjectKey(ctx context.Context, objectKey string) (Image, bool, error)
	FindByID(ctx context.Context, id ImageID) (Image, error)
	FindByIDs(ctx context.Context, ids []ImageID) ([]Image, error)
	Create(ctx context.Context, img *Image) error
	UpdateStatus(ctx context.Context, id ImageID, status Status) error
	// CompareAndUpdateStatus 仅在当前库中状态等于 from 时原子更新为 to（防并发覆盖终局 block）。
	CompareAndUpdateStatus(ctx context.Context, id ImageID, from, to Status) (bool, error)
	List(ctx context.Context, q Query) ([]Image, int64, error)
	SoftDeleteMany(ctx context.Context, ids []ImageID) error
	// DeleteWithRefs 在一个事务里删引用再硬删图片。
	DeleteWithRefs(ctx context.Context, ids []ImageID) error
}

// AuditStore 暂存"审核回调先到、图片还没入库"的审核结论。
type AuditStore interface {
	Store(ctx context.Context, objectKey, status string, ttl time.Duration) error
	// Consume 读取并删除；found=false 表示没有暂存结论。
	Consume(ctx context.Context, objectKey string) (status string, found bool, err error)
}

// TaskStore 是上传任务的缓存端口。
type TaskStore interface {
	Save(ctx context.Context, task *Task, ttl time.Duration) error
	Get(ctx context.Context, id uint64) (*Task, error)
	GetIDByObjectKey(ctx context.Context, objectKey string) (uint64, error)
	Lock(ctx context.Context, id uint64, ttl time.Duration) (unlock func(), locked bool, err error)
}

// ObjectStorage 是对象存储端口。
type ObjectStorage interface {
	Token(policy Policy) (Token, error)
	VerifyCallback(req *http.Request) (bool, error)
	Stat(bucket, key string) (ObjectInfo, error)
	Delete(bucket, key string) error
	ImageInfo(key string) (ImageInfo, error)
	ObjectURL(key string) string
	// Probe 探测一条完整 URL 的状态码与字节数（后台样式探活用）。
	Probe(ctx context.Context, rawURL string) ProbeResult
	// Censor 主动调用内容审核，返回管控建议（pass / review / block）。
	//
	// 返回 error 表示审核没跑起来（网络/鉴权/接口变更），调用方必须保持待审核，
	// 不能把"调用失败"当成"通过"。
	Censor(ctx context.Context, bucket, objectKey string) (suggestion string, err error)
	// SetEnabled 在存储侧启用/禁用对象（疑似违规时禁掉，人工放行时解禁）。
	SetEnabled(ctx context.Context, bucket, objectKey string, enabled bool) error
}

// ProbeResult 是一次 URL 探测的结果。
//
// 为什么需要它：七牛的图片样式名填错时返回 **404 而不是回退原图**，
// 后台没有探活就只能等线上图片全裂才发现。
type ProbeResult struct {
	Status int
	Size   int64
	// Error 非空表示探测本身失败（网络错误等），此时 Status 为 0。
	Error string
}

// IDGenerator 生成图片与任务 ID。
type IDGenerator interface {
	NextImageID() ImageID
	NextTaskID() uint64
}

// Clock 提供当前时间。
type Clock interface {
	Now() time.Time
}

// Logger 是窄日志接口。
//
// Infof 是给"正常跑完的结论"用的：孤儿图清单的产出就是一行结论，
// 只记 warn/error 的话，运维事后翻日志会以为任务从来没跑过。
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}
