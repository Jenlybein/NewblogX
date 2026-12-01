# ADR-0037：发布链路串行化与三道闸门可配置

- 状态：已交付
- 日期：2026-12-01
- 来源：GitHub #497（父票），子票 #498–#505；2026-12-01 配合 #534 / [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) 将 `ai.enable` 归回「AI 助手 → 基础与外观」

## 背景与问题

发布判定原本是三条**并行**的闸门：关键词过滤、质量评分、AI 合规判定。三条各自读配置、各自决定文章去哪，彼此不知道对方已经拒了，带来三类问题：

1. **花了不该花的钱**：一篇明显命中拦截词的稿子已经注定不过，但质量评分与 AI 合规判定仍会各调一次模型。
2. **闸门开关不完整**：质量闸门只有一个 `enabled`，缺少「评分本身要不要产生」的总开关——关掉闸门后系统依然为每篇稿子调用评分模型，读者站和写稿页仍显示分数。
3. **AI 判定不可用时只有「转人工」一条路**：运营无法在模型故障时选择延迟重投、退回草稿或临时兜底放行。

此外，关键词命中处置原本只有「打星照发」与「直接拒发」两档，缺少「退回草稿让作者修改」的中间档。

## 决策

### 1. 串行短路（关键词 → 质量 → AI）

判定链改为串行，任一环给出非放行结论即短路：

- 关键词命中且处置非「放行」→ 后面的质量评分、AI 合规判定、额度扣减全部不发生；
- 质量闸门判不过 → 不调 AI 合规判定；
- 前一环放行才进入下一环。

短路既省模型费用，也让「文章为什么没过」只有唯一原因，避免三条并行判定给出矛盾反馈。

### 2. 命中处置三档（拦截）/ 两档（观察）

`content_filter.auto_dispose` 的字段值域为：

| 档位 | 可选处置 | 文章落点 | 评论落点 |
| --- | --- | --- | --- |
| 拦截词 `block_action` | `release` / `draft` / `reject` | 打星照发 / 退回草稿 / 落已拒绝 | 打星 / 拒收 / 拒收 |
| 观察词 `watch_action` | `release` / `draft` | 打星照发 / 退回草稿 | 打星 / 拒收 |

- 旧值 `mask` 与 `release` 同义：**读面就地映射**（`mask → release`），保存路径将其升级为 `release`。
- `draft` = 落草稿 + **提交配额不归还** + 通知作者（文案不泄露命中词）+ 仍记一条关键词风险。
- 评论只有两档语义：`draft` 与 `reject` **等价于拒收**（评论无草稿态、无申诉通道）。

### 3. 三个开关的分工（与 `ai.enable` 分层）

| 开关 | 段 | 关掉之后 |
| --- | --- | --- |
| `score_enabled`（开启质量评分） | `site.article` | 三条评分产生路径全停（提交同步评分、后台重评、发布判定补算）；读者站 / 写稿页 / 审核队列不再显示分数；**质量闸门被强制关**；评分接口统一返回 `article.score_disabled` |
| `ai_compliance_enabled`（开启 AI 合规判定加强） | `site.article` | 质量过线的文章**直接对读者可见**，不调第③层模型、不留合规结论 |
| `ai_failure_action`（AI 不可用落点） | `site.article` | 见下 |

`score_enabled` 是质量闸门的**父开关**，保存归一化时后端强写 `quality_gate.enabled=false`。`ai_compliance_enabled=false` 与 `skip_examining` 共用同一套「无需异步合规判定」的代码分支。全站 AI 能力总闸 `ai.enable` 归属 `ai` 段，位于后台「站点配置 → AI 助手 → 基础与外观」（`/site/ai`，见 [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) 与 [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md)），与「文章审核设置」里的发布闸门开关语义清晰分层，不再跨段写在「站点基础」页。

### 4. `ai_failure_action` 四档，只支配「调用失败」

| 取值 | 落点 | 代价 |
| --- | --- | --- |
| `manual`（默认） | 转人工 + 建待处理任务 | 作者要等，但误判不落在他头上 |
| `hold` | 保持审核中、无任务、次日重投 | 不需要人，但要等到明天 |
| `draft` | 退回草稿 + 通知「审核服务暂时不可用」 | 作者改不了什么（非内容问题） |
| `release` | 直接放行 + 落「未判定」+ 警告日志 | 无合规结论，事后自动撤下不生效 |

边界：模型判「存疑」或「低风险违规」是结论不是失败（仍转人工）；当日额度用尽固定 `hold`（不受此项支配）；连续三次拿不到分数仍转人工。

### 5. 两个子页、一个聚合端点

「文章审核设置」拆成四级菜单下的两个单组件子页，严格保持一页只碰一段：

```
站点配置 → 内容修改与发布 → 文章审核设置 → 审核规则（/site/article-review）
                                          → 关键词命中处理（/site/article-review/keywords）
```

两页共用聚合端点 `PUT /site/article-review`（请求体 `article` 与 `content_filter.auto_dispose` 均可选，通过 `RuntimeConfigService.Mutate` 同事务原子落库）；`PUT /site/content_filter` 与 `PUT /site/article-review` 共用用例层强类型指针补丁，缺键保留现值。

### 6. 删除 `quality_auto_release`

其语义已被 `ai_compliance_enabled=false` 完整覆盖，避免两套重复开关；存量迁移在 `-db` 中幂等执行（`quality_auto_release=true` 迁为 `ai_compliance_enabled=false`，`false` 保持默认 `ai_compliance_enabled=true`）。

## 理由与已否决方案

- **否决「三闸门并行 + 事后汇总」**：既浪费模型调用，又会给作者返回互相矛盾的驳回原因。
- **否决「命中只记事实、由各闸门各自判断」**：过滤层只报事实（`BlockTierMasked` / `WatchTierMasked`），档位判定收口在 `dispositionAfterFilter` 一处。
- **否决「评论复用 draft 进待审队列」**：评论无草稿态与申诉通道，进队列等于黑洞。
- **否决「`score_enabled=false` 时删除历史分数」**：历史分数是审计线索，重开开关应立即可见。
- **否决「`ai_failure_action=release` 同时覆盖额度用尽」**：额度用尽是可预期的资源约束，不是服务故障，不能变成绕过合规的口子。
- **否决「两子页各开独立写端点」**：聚合端点配合 `Mutate` 可单事务校验落库，避免半套配置。

## 代价 / 不做什么

- **不做**「命中词按类目分别配置处置」；当前两档口径已够解释。
- **不做**「评分关闭时隐藏历史阈值输入框」：保留置灰值，重开时不必重新猜阈值。
- **不做**「AI 失败落点按超时/5xx/网络细分」与「评论命中进申诉通道」。
- **接受**：`ai_failure_action=draft` 时需在通知文案里明确告知为服务暂不可用，避免作者误以为正文违规反复改稿。
- **有意偏差（数据迁移放进 `-db`）**：这三个新开关的零值恰好是「关」，缺键会静默翻转线上语义，因此把幂等数据迁移放进每次部署必跑的 `-db`（只改 JSON 数据、不新增列/改表结构），避免手工迁移窗口遗漏。

## 当前生效约束

1. 判定链**必须串行**：关键词 → 质量 → AI；任一环非放行即短路，后续环节不得被调用。
2. 过滤层**只报事实**（`BlockTierMasked` / `WatchTierMasked`），档位判定只在 `dispositionAfterFilter` 一处；白名单覆盖的命中算未命中。
3. `score_enabled=false` ⇒ `quality_gate.enabled` 必须为 `false`，由后端归一化强写，不依赖前端置灰。
4. `score_enabled=false` 时评分接口（`POST /api/ai/scoring/article` 三个 type）一律返回 `article.score_disabled`（`1001`）。
5. `ai_failure_action` 只支配「调用失败」；模型结论与额度用尽**不得**读它。
6. 评论面只有二档：`release` 打星、其余一律拒收。
7. 聚合端点 `PUT /site/article-review` 必须同事务原子落库（`RuntimeConfigService.Mutate`）；`PUT /site/content_filter` 与 `PUT /site/article-review` 共用强类型指针补丁（缺键保留现值）。
8. 旧值 `mask` 与空串在读面统一经 `conf.ContentFilterAutoDispose.Effective()` / `conf.EffectiveContentFilterAction()` 映射为 `release`，保存路径负责升级。
9. 同步落点与异步发布判定共用 `PublishPolicy.NeedsAsyncJudge()`。
10. 新增布尔/枚举字段必须在 `config/site_default_settings.yaml` 显式写出默认值；`ai.enable` 统一归属「站点配置 → AI 助手 → 基础与外观」（`ai.basics`），「站点基础」页不再跨写 `ai` 段。

## 相关代码与文档

- 配置形状：[backend/conf/site/enter.go](../../backend/conf/site/enter.go) · [backend/conf/conf_content_filter.go](../../backend/conf/conf_content_filter.go) · [backend/conf/conf_ai.go](../../backend/conf/conf_ai.go)
- 默认值：[backend/config/site_default_settings.yaml](../../backend/config/site_default_settings.yaml)
- 归一化与校验：[backend/internal/site/app/service.go](../../backend/internal/site/app/service.go)
- 短路与落点：[backend/internal/article/app/filter.go](../../backend/internal/article/app/filter.go) · [backend/internal/article/app/create.go](../../backend/internal/article/app/create.go) · [backend/internal/article/app/update.go](../../backend/internal/article/app/update.go) · [backend/internal/article/app/submit_outcome.go](../../backend/internal/article/app/submit_outcome.go)
- 发布判定与评论面：[backend/app/publish_judge.go](../../backend/app/publish_judge.go) · [backend/app/outbox_wiring.go](../../backend/app/outbox_wiring.go) · [backend/internal/comment/app/service.go](../../backend/internal/comment/app/service.go) · [backend/app/comment_wiring.go](../../backend/app/comment_wiring.go)
- 端点与页面：[backend/internal/site/adapter/http/handler_runtime_sections.go](../../backend/internal/site/adapter/http/handler_runtime_sections.go) · [frontend_admin/app/components/settings/SettingsArticleReview.vue](../../frontend_admin/app/components/settings/SettingsArticleReview.vue) · [frontend_admin/app/components/settings/SettingsHitDisposition.vue](../../frontend_admin/app/components/settings/SettingsHitDisposition.vue) · [frontend_admin/app/utils/menu.ts](../../frontend_admin/app/utils/menu.ts)
- 关联决策与文档：[ADR-0023](./0023-quality-gate.md) · [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [ADR-0032](./0032-content-filter.md) · [ADR-0036](./0036-comment-moderation.md) · [ADR-0038](./0038-ai-agent-multi-model-routing-and-resumable-runs.md) · [配置分层](../architecture/configuration.md) · [GLOSSARY · 发布链路](../../GLOSSARY.md)
