# ADR-0023：异步发布质量闸门——木桶判定、形态硬封顶与策略文本

- 状态：已交付
- 日期：2026-11-13（已合并原 ADR-0030 异步判定；同步评分方案与 `quality_auto_release` 均已退场）
- 来源：[#306](https://github.com/Jenlybein/NewblogX/issues/306) · [#386](https://github.com/Jenlybein/NewblogX/pull/386) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md)

## 背景与问题

投稿评分原本只用于发布后的展示，缺乏发布前质量把关。早期尝试在提交请求内同步评分（5–30 秒）导致 15 秒 HTTP 客户端超时误报；同时只看加权总分会让「两行祝福语」凭借无语病拿高分混过线。需要一套**不阻塞提交请求、短板不可抵消、宽严可热调且失败关闭**的质量闸门。

## 决策

1. **提交立即返回，质量判定异步串行执行**：
   - 提交请求不再调用模型，顺序固定为「内容过滤 → 配额预占 → 同步风险扫描 → 落库 `Published + pending_review` → 立即返回」。
   - 发件箱内由 `internal/article/app/publish_judge.go`（`Service.JudgePendingPublish`）按**「评分 → 质量判定 → AI 合规判定」**串行执行；质量未过直接短路，不再调合规模型。
2. **父开关与开启前置校验**：
   - `site.article.score_enabled` 是质量闸门的父开关；关闭时后端归一化强写 `quality_gate.enabled=false`，三条评分路径全停，评分接口返回 `article.score_disabled`。
   - 开启质量闸门时保存动作强制校验 AI 可用（总闸 + 启用模型），不满足返回 `article.quality_gate_requires_ai`。
3. **放行用木桶判定 + 总分灰带**：
   - 放行条件：`总分 ≥ pass_score + gray_band_width` **且**六维每一项 `≥ pass_score`。
   - 灰带只加在总分上吸收模型 ±2 分抖动；维度下限不加灰带。`weak_dimensions` 只列 `< pass_score` 的维度（低分在前）；`gap` 只表总分差额（被维度卡住时为 `0`）。
4. **评分温度恒为 0、结果必须落库**：
   - 评分场景温度固定 `0`（不跟随站点 `ai.temperature`），确保可复现。
   - 评分结果单行 Upsert 落库，避免重复计费；不重算存量文章。
5. **策略文本 + 代码侧形态硬封顶**：
   - 评分宽严由 `skills/scoring/SKILL.md`（`ai.scene_skills.scoring`）注入，代码保留 JSON 解析契约与不可让渡底线（冲突以更严者为准）。
   - 代码硬封顶（`ai_scoring_shape.go`）：正文 `< 100` 字或 `< 3` 自然段 → `completeness ≤ 30`、`structure ≤ 45`、总分 `≤ 40`；纯寒暄/祝福/致谢/链接 → 总分 `≤ 30`、`completeness ≤ 20`；总分 `≤ 最低维度 + 15`。拿不到维度分时退回只看总分，缺失维度兜底分 `40`。
6. **未达标落点与失败关闭**：
   - 质量未达标 → `Article.DemoteForQuality` 退回草稿 + 幂等站内通知（带分数与放行线），作者改完可重投。
   - 拿不到可用分数（网络/超时/非 JSON）→ 失败关闭：前两次返回错误重试，连续三次转人工（独立计数，不静默放行）。
7. **及格线与四档界自由可配**：不做交叉校验；零 DDL（复用既有评分表）。

## 理由与已否决方案

- **否决同步评分 / 调大 HTTP 超时**：同步等待 15–30 秒既卡死作者界面，又在超时临界点造成「前端报错、后端成功」的幽灵态。
- **否决 AI 不可用时 fail-open**：等于给灌水者留旁路。
- **否决只看总分或只靠提示词约束**：短句礼节文会凭无语病拿高分；提示词不能替代代码硬封顶。
- **否决 `quality_auto_release` 独立开关**：已由 [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) 的 `ai_compliance_enabled=false` 完整覆盖并删除。

## 代价 / 不做什么

- 存在短暂的「已发布待可见（`pending_review`）」窗口；
- 精炼短笔记（< 100 字或 < 3 段）会被硬封顶拦截在草稿；
- 不保留历史评分版本，不提供评分误判申诉通道，不做多采样取中位数。

## 当前生效约束

1. 提交 HTTP 路径**不得**出现模型调用（生产 `QualityGatePolicy.Deferred` 恒为 `true`）；异步编排收口在 `internal/article/app/publish_judge.go`，经消费方窄端口注入。
2. `domain.Article.PublishForCompliance` 必须校验合法 `domain.QualityClearance`（`Passed` / `NotConfigured`），零值凭据一律返回 `ErrQualityNotApproved`。
3. `score_enabled=false` ⇒ 后端归一化强写 `quality_gate.enabled=false`；开启闸门必检 AI 可用（`article.quality_gate_requires_ai`）。
4. 评分温度恒为 `0`；木桶判定 = 总分 `≥ pass_score + gray_band_width` 且六项均 `≥ pass_score`；形态硬封顶数字只在 `backend/internal/ai/scoring/ai_scoring_shape.go` 声明一次，改动必同步 `skills/scoring/SKILL.md` 与测试。
5. 质量未达标只能退回草稿并发幂等通知（带分数与放行线）；拿不到分数失败关闭（前两次重试、第三次转人工）。
6. 维度中文名只在前端 `frontend/app/utils/scoreDimensions.ts` 一处映射；及格线与档界不做交叉校验；零 DDL。

## 相关代码与文档

- 判定与编排：`backend/internal/article/app/{publish_judge.go,quality_gate.go,create.go,update.go,port.go}` · `backend/app/publish_judge.go`
- AI 评分与封顶：`backend/internal/ai/scoring/{ai_scoring.go,ai_scoring_prompt.go,ai_scoring_shape.go}` · [`skills/scoring/SKILL.md`](../../skills/scoring/SKILL.md)
- 前端：`frontend/app/utils/scoreDimensions.ts` · `frontend/app/composables/useStudioPublish.ts`
- 关联决策：[ADR-0021](./0021-runtime-policy-skills.md) · [ADR-0022](./0022-submit-quota.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [GLOSSARY · 发布质量闸门](../../GLOSSARY.md)
