# ADR-0032：全局内容过滤与评论管理

- 状态：已交付
- 日期：2026-11-28（已合并原 ADR-0036 评论管理及后续白名单/规模/改名拒收/三档处置修订）
- 来源：腾讯云违规通知自查（#394–#403）· 垃圾评论处置 · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md)

## 背景与问题

早期词表机审分散在文章与评论两处且匿名可读、匹配仅做 `ToLower` 易绕过、昵称/简介/私信/合集零过滤；同时评论审核队列导致评论区卡顿，却又缺少事后批量删评与处置账号的后台入口。需要一套**全站唯一、落库前生效、词表不公开**的过滤层，以及配套的事后评论管理与风险处置闭环。

## 决策

### 1. 全局内容过滤（第 11 段 `content_filter`）

1. **旧词表机审与评论审核整体退场**：删除旧的两处词表机审与评论「审核中」状态/AI 评审/人工队列；评论 `status` 收敛为已发布 / 已删除，存量审核中评论由启动迁移 `RetireCommentExamining` 幂等退役。
2. **全站七个文本面落库前过滤**：`content_filter` 仅后台读写（绝不进匿名公开端点）。覆盖文章标题与正文、评论、昵称、用户名、简介、私信、合集标题与描述：
   - **昵称与用户名（`SurfaceUsername` / `nickname`）**：命中即拒绝（返回 `user.name_blocked`，不落库），仍写风险记录。
   - **文章与评论**：过滤层只报事实（`BlockTierMasked` / `WatchTierMasked`），默认按 rune 等长替换为 `*` 后落库；同时按 `content_filter.auto_dispose` 参与发布链第①环处置（文章三档 `release`/`draft`/`reject`，评论二档 `release` 打星 / 其余拒收，详见 [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md)）。
   - **简介 / 私信 / 合集**：落库前替换为等长 `*`，不保留原文快照。
3. **引擎与归一化**：采用 `github.com/yihleego/trie`（AC 自动机）。全角→半角、拉丁小写、零宽字符换哨兵保持 1:1 rune 对齐，并构造「压掉空白与分隔符」的影子串映射回原文下标替换；启动构建（失败阻断启动），后台保存经 `atomic.Value` 原子切换。
4. **词表、两层白名单与必需类目红灯**：
   - 初始词表源自 `houbb/sensitive-word-data`（Apache-2.0，见 [`docs/third-party/content-filter-wordlist.md`](../third-party/content-filter-wordlist.md)），默认不截断（`--limit 0`），无标签词按类目证据收纳，可配 `covering-stems.mjs` 补齐缺失主干。**涉政（`politics`）与暴恐（`violence`）词只进部署侧数据库，绝不进仓库、默认 yaml 或 CI 日志。**
   - 白名单分两层：`whitelist`（词级，完全放行）与 `whitelist_phrases`（短语级，仅豁免该连续短语区间，保住高危词拦截力）；引擎合并为区间覆盖语义。
   - 必需类目（`contentfilter.RequiredCategories`：`politics` / `violence`）缺失时，启动/保存打 Warn、`-filter-coverage` 报警、后台页顶出红条（`missing_required_categories`）。
   - 上线与清洗顺序固定：`-filter-import` → `-filter-coverage` → `-filter-sweep`（dry-run 确认后再 apply）→ 重建 ES 索引；所有回写路径必须整段回写，禁止手写字面量丢字段。
5. **关键词风险页与账号处置**：
   - 命中写入 `content_filter_hit`（含 ±20 字上下文，保留 90 天可配；写失败不阻断主流程）。
   - 后台「审核 → 关键词风险」提供四个处置动作：删除内容（复用各模块用例，昵称/用户名重置、简介清空）、忽略、封禁（`status=3` + 吊销会话）、禁言（1–365 天或永久，只拦发布类动作，到期惰性判定 + 每小时对账）。
   - 后台词表页配合 nginx `application/json` gzip 与前端 600 条分页窗口避免大词表卡死。

### 2. 评论管理与读者站行内删除

1. **管理端「文章管理 → 评论管理」（`/articles/comments`）**：后端四个管理员端点（`GET /api/comments/admin/list`、`DELETE /api/comments/admin` 批量 1–100 条、`POST /api/comments/admin/mute`、`POST /api/comments/admin/ban`），支持五维筛选（关键词 / 用户 / 文章 ID / 时间 / 状态）、`has_more` 分页、逐条回报删除结果、永久禁言走 `MuteForever`（写 DATETIME 上界 `9999-12-31`，避免撞 `NormalizeMuteDays` 365 天上限）；三写动作均记 `action_audit_logs`。
2. **读者站行内删除**：对管理员 / 评论作者 / 文章作者可见（与 `domain.CanDelete` 同口径），删除后重取对应楼层。
3. **删除统一入口与判据**：所有评论删除统一走 `comment/app.Service.Remove`（级联同根回复、清点赞、扣 `comment_count`）；管理端「已删除」判据以 `deleted_at` 与 `status` 联合判断（软删只写 `deleted_at`）。

## 理由与已否决方案

- **否决「原文落库、读时替换」**：读面过多（详情/摘要/ES/AI/WS/sitemap），漏一处即泄露。
- **否决「词表放 `site` 段」**：`GET /api/site/site` 匿名可读，会直接暴露完整词表。
- **否决「短词边界规则」**：中文无空格，按非汉字边界会掐掉「买炸弹」「办假证书」等核心短词拦截。
- **否决「恢复评论人工审核」**：事前卡评论比事后处置成本高；统一用内容过滤 + 事后管理页闭环。

## 代价 / 不做什么

- 落库前无差别替换不保留原文（误报不可恢复，靠两层白名单持续收敛）；
- 质量闸门与 AI 合规读到的是打星后文本；
- 评论删除/禁言理由暂不自动下发通知，不做评论申诉恢复与全文检索引擎。

## 当前生效约束

1. 公开面不得出现未替换的命中词；新增文本面必须接入过滤并补测试；昵称/用户名命中直接拒收并记风险。
2. `content_filter` 段不得进匿名可读端点；词表与命中词不得进公开仓库、默认 yaml 或 CI 日志。
3. 过滤在落库前完成；引擎构建失败阻断启动，风险记录写失败不阻断主流程；配置回写必须整段回写。
4. 评论不再有审核中状态；所有评论删除必须经 `comment/app.Service.Remove`，管理端列表已删除判据必须同时看 `deleted_at` 与 `status`。
5. 禁言/封禁能力只在合成根桥接（`app/filter_wiring.go`、`app/comment_wiring.go`），模块间零 import；永久禁言走 `MuteForever`。

## 相关代码与文档

- 过滤引擎与模块：`backend/internal/platform/contentfilter/` · `backend/internal/filter/` · `backend/conf/conf_content_filter.go`
- 评论管理：`backend/internal/comment/{domain,app,adapter}` · `backend/app/comment_wiring.go` · `backend/internal/user/app/mute_permanent.go` · `frontend_admin/app/components/articles/CommentManager.vue`
- 词表脚本与声明：`scripts/content-filter/` · [`docs/third-party/content-filter-wordlist.md`](../third-party/content-filter-wordlist.md)
- 关联决策：[ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [ADR-0037](./0037-publish-chain-gates-and-serial-filtering.md) · [GLOSSARY · 内容过滤 / 评论管理](../../GLOSSARY.md)
