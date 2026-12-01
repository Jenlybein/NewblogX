package ai

import (
	"context"

	"myblogx/internal/kernel/ctype"
)

// CallMeta 是一次 AI 调用的语义元信息：谁在用、用在哪。
//
// 为什么放 ctx 而不是加函数参数：调用链是
// handler → app.Service → 6 个业务子包 → ai.Chat，
// 加参数要改 10 个调用点 + 6 个子包签名，而这些信息对业务逻辑本身毫无用途，
// 纯粹是"给日志与额度看的"。ctx 本来就已经全链路透传（客户端断开要能取消上游请求）。
type CallMeta struct {
	// Scene 是功能场景，见下面 7 个常量。空值表示"没标注"，后台会显示为 -。
	Scene string
	// UserID 是触发这次调用的用户；零值表示匿名或异步任务（如 outbox 补评分）。
	//
	// 类型必须是 ctype.ID 而不能是 uint64：雪花 ID 超出 JS 安全整数，
	// 裸整型会让契约把它印成 integer，前端拿到的 ID 会悄悄丢精度（R12 会拦）。
	UserID    ctype.ID
	RequestID string
	TraceID   string
	// PromptVersion 是这次调用所用策略文本的版本号（运行时策略 skill 的
	// SKILL.md 字节哈希前 12 位）。空值表示这次调用没有绑定策略文本。
	//
	// 它来自内容哈希而不是手写常量：运营改文案时版本自动变，调用记录与
	// 文件内容不会各说各话（#310 / ADR-0021）。
	PromptVersion string

	// IsAdmin 表示触发者拥有管理员身份；为真时这次调用不占每日额度。
	//
	// 它必须是布尔而不是角色枚举：internal/ai 不该知道"管理员"在数据库里
	// 是哪个数字，判定留在拿到登录态的那一处（HTTP handler 与异步链路的装配层）。
	IsAdmin bool

	// Billing 是这次调用在额度记账上的档位，默认 BillingNormal。
	Billing Billing
}

// Billing 是一次调用的额度记账档位。
type Billing int

const (
	// BillingNormal 是默认：每次出站调用扣一次额度。
	BillingNormal Billing = iota
	// BillingPrecharged 表示本次动作已经在入口预扣过（评分等一次动作多次调用），
	// 出站口看到它就不再重复扣。
	BillingPrecharged
	// BillingUnmetered 表示只记日志、完全不占额度（异步补评分这类系统链路）。
	BillingUnmetered
)

// 场景标识。
//
// 集中一处定义而不是在各子包里各写字面量：后台的场景筛选下拉、首页图例、
// 日志上报三处都读它，分散写就会出现 "search_answer" 与 "searchAnswer"
// 这种永远匹配不上的脏维度，而且不会报错。
const (
	SceneScoring       = "scoring"
	SceneMetainfo      = "metainfo"
	SceneOverwrite     = "overwrite"
	SceneDiagnose      = "diagnose"
	SceneSearchRewrite = "search_rewrite"
	SceneSearchAnswer  = "search_answer"
	// SceneModeration 是投稿的**合规判定**（票 312 / ADR-0024）。
	//
	// 单开一个场景而不是并进 scoring：两者判的是不同的问题（写得好不好 vs
	// 能不能发），成本、失败率与超时都要分开统计；混在一起就没法回答
	// "合规判定这个月花了多少钱、失败率多少"。
	SceneModeration = "moderation"
	// SceneAgentChat 是全站智能体对话（导览 / 伴读 / 客服，票 #536）。
	SceneAgentChat = "agent_chat"
	// SceneArticleCompanion 是文章阅读页上下文伴读与划词解惑（票 #537）。
	SceneArticleCompanion = "article_companion"
	// SceneAgentRouter 是全站智能体轻量意图分流（票 #538；未显式配置路由时默认优先走 fast 档位）。
	SceneAgentRouter = "agent_router"
	// SceneAgentDOM 是全站智能体页面 DOM 操控独立额度与审计场景（票 #550）。
	SceneAgentDOM = "agent_dom"
)

// callMetaKey 是 ctx 里存取 CallMeta 的私有键类型（避免和其他包的键撞车）。
type callMetaKey struct{}

// WithCallMeta 在 ctx 上合并一次补丁，非零字段覆盖。
//
// 合并而不是覆盖整份：handler 只知道"谁在调"（UserID/RequestID），
// service 只知道"调的是哪个功能"（Scene），两处先后写入不该互相清空。
//
// 返回新 ctx 而不改原对象：ctx 可能被多个 goroutine 共享（比如 SSE 写协程），
// 原地改内部指针就是数据竞争。
func WithCallMeta(ctx context.Context, patch CallMeta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	current := callMetaFrom(ctx)
	if patch.Scene != "" {
		current.Scene = patch.Scene
	}
	if !patch.UserID.IsZero() {
		current.UserID = patch.UserID
	}
	if patch.RequestID != "" {
		current.RequestID = patch.RequestID
	}
	if patch.TraceID != "" {
		current.TraceID = patch.TraceID
	}
	if patch.PromptVersion != "" {
		current.PromptVersion = patch.PromptVersion
	}
	if patch.IsAdmin {
		current.IsAdmin = true
	}
	// 档位零值是 BillingNormal，所以只有显式的"预扣 / 不计费"才会覆盖，
	// 补丁没法把一次调用改回普通计费 —— 这正是想要的：预扣态只由入口设置。
	if patch.Billing != BillingNormal {
		current.Billing = patch.Billing
	}
	return context.WithValue(ctx, callMetaKey{}, current)
}

// CallMetaFrom 取出当前的调用元信息（零值表示没有标注）。
//
// 导出给用例层用：动作级预扣需要读 handler 已经写进来的 UserID / IsAdmin，
// 但不需要（也不应该）能改写它。
func CallMetaFrom(ctx context.Context) CallMeta { return callMetaFrom(ctx) }

// callMetaFrom 取出当前的元信息；没有就返回零值。
func callMetaFrom(ctx context.Context) CallMeta {
	if ctx == nil {
		return CallMeta{}
	}
	if value, ok := ctx.Value(callMetaKey{}).(CallMeta); ok {
		return value
	}
	return CallMeta{}
}
