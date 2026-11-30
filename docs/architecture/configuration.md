# 配置分层与后台化（2026-10-29 定稿）

> **这份文档是什么**：把"站点自己的配置"从环境变量搬到数据库 + 后台页面这件事的
> 设计说明——分几层、为什么这么分、存储为什么是这个形状、代价是什么。写法同 v1：
> 只留能支撑决策的事实与数字。
>
> **什么时候翻它**：
> - 要加一个新的"后台可改配置项" → §二 判据 + §三 合并规则
> - 改完配置发现"没生效" → §四 的闭包约定
> - 想知道某个字段为什么改了不算数 → §七 第 3 条
> - 想再加一个配置 Tab / 配置段 → §六
>
> **历史决策**：v1 时期的背景与硬约束见 [overview](./overview.md)；决策清单见 [ADR 索引](../adr/README.md)。

---

## 一、问题不是"配置难找"，是"开关和密钥不配套"

模板开箱状态里有三个坑，共同形状是**开关开着、凭据没配**：

| 开关 | 缺什么 | 用户看到什么 |
| --- | --- | --- |
| `login.email_login` 默认 true | 没配 SMTP | 点「获取验证码」直接报错 |
| `ai.enable` 默认 true | 占位 token | 每次对话被上游拒 |
| `qiniu` / `qq` 默认 false | —— | 反而没事，因为开关是关的 |

前两个不是代码缺陷，是"配置缺一半"。而配置散在 `.env` 里的另一个代价是：改一行就得
重启整个后端（compose 的 env 是启动时注入的），所以没人愿意改，坑就一直躺着。

**结论**：把这类配置整体搬进数据库，由管理员在后台改，改完即时生效；`.env` 只留
"进程怎么跑"。

---

## 二、三层模型与判据

| 层 | 载体 | 谁改 | 生效时机 | 例子 |
| --- | --- | --- | --- | --- |
| 进程级 | `settings.yaml` + 环境变量 | 部署者 | 启动时 / 重启 | 监听地址、DB 连接、JWT 密钥、日志目录、CDC 位点目录 |
| 业务默认值 | `site_default_settings.yaml` | 仓库 | 库里没有该段时灌入 | 备案号初值、上传白名单、登录策略初值 |
| 运行时配置 | `runtime_config_models` 表 | 管理员（后台） | 下一次请求 | 邮件密钥、AI 密钥、七牛密钥、日志级别、审核开关 |

**判据一句话**：改它会不会影响"**进程怎么跑**"？

- 会（监听哪个端口、连哪个库、日志写哪个目录、CDC 从哪起）→ 环境变量。
  这类值改了必须重启，而且改错会让进程起不来 —— 不该由网页决定。
- 不会（邮件用哪个模板、AI 用哪个模型、要不要审核评论）→ 后台。
  这类值改错只是功能不生效，能立刻改回来，正好适合放在网页上。

**为什么不干脆全搬到后台**：`settings.yaml` 里剩下的是"进程启动前就必须知道"的东西——
没有数据库地址就连不上装配置的那张表，没有 JWT 密钥就谁都不认。这是自举问题，不是取舍。

---

## 三、存储形态：一段一行 JSON

```sql
CREATE TABLE IF NOT EXISTS `runtime_config_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` / `updated_at` / `deleted_at` datetime(3),
  `name` varchar(32) NOT NULL,   -- 十一段：site / ai / mail / storage / oauth / sms / log / deco / image_gc / content_filter / captcha（upload 已随 #418/#422 并入 storage）
  `payload` longtext NOT NULL,   -- 一段完整 JSON
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_runtime_config_models_name` (`name`)
)
```

### 3.1 为什么不是一段两列（`mail_secret_id` / `mail_region` / …）

**被零 DDL 红线否决的**：`-db` 只做加法——建表（`CREATE TABLE IF NOT EXISTS`）与**补列**
（登记在 `backend/internal/platform/mysql/ddl/migrate.go` 的 `columnAdditions`），
不做改名、改类型、删列（ES 投影靠 CDC 按列名解析，改列会让投影和库对不上）。
列化意味着**每加一个配置字段都要往补列登记表里加一条，并在部署时跑一次 `-db`**
（老库上 `CREATE TABLE IF NOT EXISTS` 是空操作，不补列就永远是 `Unknown column`）；
JSON 段则是加字段零迁移。

### 3.2 为什么不是一字段一行（EAV）

读一次完整配置要扫 N 行、每行都要做类型转换、写入要开事务保证原子性。而配置读取发生在
**每个请求**上（见 §四），把一次主键查询换成 N 行扫描是纯亏。

### 3.3 深度合并规则（"加字段零迁移"的实现）

新代码读旧 JSON 时，缺的字段要能自动补上默认值。合并规则三条：

| 情况 | 行为 | 为什么 |
| --- | --- | --- |
| 值为 `null` | **不覆盖**默认值 | 前端把未填项传成 null 时不该清掉基线 |
| 两边都是对象 | 递归合并 | 只加了一个子字段时不必重写整段 |
| 数组 | **整体替换** | 上传白名单这类"删一项"的语义，合并会变成只增不减 |

代码在 `backend/internal/platform/config/merge.go`，单测覆盖了这三条。
注意边界：**深度合并只发生在冷启动 / 重载从数据库解码旧 JSON 时**（`decodeSection`）；管理端 `PUT /site/<段名>` 仍是**整段覆盖**（前端按 ADR-0029 走读-改-写），唯一例外是 `PUT /site/content_filter` 与 `PUT /site/article-review`（ADR-0037），二者采用强类型指针补丁（`ContentFilterPatch` / `AutoDisposePatch`）在 `RuntimeConfigService.Mutate` 写锁内按字段级补丁合并。

### 3.4 密钥加密落库（secretbox）

`sectionRegistry.Secrets` 统一声明四处密钥字段（`mail.secret_key` / `storage.secret_key` / `oauth.app_key` / `sms.access_key_secret`）：写库前在副本上经 `secretbox`（`BLOGX_CONFIG_SECRET_KEY`）加密成 `enc:v1:...` 落库，读入内存时解回明文供消费方无感使用，管理端出边界时由 `MaskSecrets` 遮蔽为占位符，写回时在 `Mutate` 写锁内由 `ResolveSectionSecrets` 还原占位符。五处操作（加密、解密、历史明文迁移、后台遮蔽、占位符回滚）全部从 `sectionRegistry.Secrets` 一处派生。

---

## 四、Provider 闭包：热更新只有这一种写法

所有消费点拿到的不是配置**值**，而是取值**函数**：

```go
// 错的：启动时快照，改完要重启
type Service struct{ cfg conf.Mail }
// 对的：每次用时现读
type Service struct{ cfg func() conf.Mail }
```

现在一共 **11 个文件、25 处读取点**，全部是现读，没有任何启动时快照。最典型的四个：

| 消费点 | 为什么必须是闭包 |
| --- | --- |
| `emailCodeBridge`（发验证码） | 管理员刚填完 SES 密钥就点「获取验证码」，不能要求他重启服务 |
| `qiniuStorage`（传图） | 关掉七牛后，上传接口要立刻改口说"站点未启用图片上传" |
| `middleware.Runtime.logConfig()` | 日志级别改完要作用在下一次请求，否则"调成 debug 看日志"永远看不到 |
| `cron_wiring` 的清理任务 | 保留天数在任务**执行时**读，而不是排期时读 |

### 敏感字段的三态（这里最容易写错）

| 前端传什么 | 后端当作 | 结果 |
| --- | --- | --- |
| `"******"`（`domain.SensitivePlaceholder`） | "没改" | 沿用库里的旧值 |
| `""` | "清空" | 真的写成空串 |
| 任意其它字符串 | "改成这个" | 覆盖 |

漏掉第一态的直接后果：管理员改一下「发件人显示名」，顺手把密钥字段原样提交，
密钥就被写成 `******`，下一次发信全挂。所以遮蔽与占位符回滚均从 `sectionRegistry.Secrets`
一处派生（`config.MaskSecrets` / `config.ResolveSectionSecrets`），并在 `RuntimeConfigService.Mutate`
写锁内针对最新快照执行，消除并发读-改-写竞态。

---

## 五、十一个配置段

这十一段（原 `upload` 段已随 #418/#422 并入 `storage` 退场）都由 `backend/internal/platform/config/registry.go` 的 `sectionRegistry` 一处登记：
补种、全量解码、缓存应用、加解密、迁移、遮蔽与写入校验都从它派生，**漏登记在写库前直接失败**（不再「警告后缓存不更新」）。写路径统一收口为 `RuntimeConfigService.Mutate`（写锁保护的原子读-改-写，支持单事务写多段，如 `PUT /site/article-review` 同时写 `site` 与 `content_filter`）。理由与否决链见 [ADR-0020](../adr/0020-config-section-registry-and-named-sections.md)。

| 段 | 类型 | 真正生效的地方 | 生效时机 |
| --- | --- | --- | --- |
| `site` | `conf.Site` | 站点信息、SEO、登录开关与限流、审核开关 | 下一次请求 |
| `ai` | `conf.AI` | AI 对话与文章评分、七个场景的每人每日额度 | 下一次调用 |
| `mail` | `conf.Mail` | 腾讯云 SES `SendEmail`（模板发信）及邮箱登录/发码限流 | 下一次发信 |
| `storage` | `conf.QiNiu` | 上传 token、上传格式白名单、图片样式与审核、URL 反解、image-ref 同步 | 下一次上传 |
| `oauth` | `conf.QQ` | QQ 登录回调与开关 | 下一次登录 |
| `sms` | `conf.SMS` | 阿里云 PNVS 短信认证的密钥、接入点、签名、模板、手机登录开关与限流 | 下一次发码 |
| `log` | `conf.Logrus` | 日志级别、请求日志、查询限额、清理窗口 | 级别立即，其余下一次请求 |
| `deco` | `conf.Deco` | 光标挂件的开关、站标尺寸、挂绳几何与物理（含约束刚度）、描边、静止轻晃、帧率上限与指针端偏移 | 下一次页面请求 |
| `image_gc` | `conf.ImageGC` | 孤儿图回收的总开关、宽限期与单批上限 | 下一次回收任务 |
| `content_filter` | `conf.ContentFilter` | 内容过滤的词表（词 / 档位 / 类目）、**词级白名单**、**短语级白名单**、命中记录保留天数、命中自动处置 | 保存后原子重建，下一次过滤 |
| `captcha` | `conf.Captcha` | 图形验证码总开关与四个入口闸门、驱动、图片尺寸、字符数、字符集、噪点、三种干扰线、背景色、有效期、失败文案（**仅后台、无公开读**；闸门生效值经 `GET /site/login_capabilities` 公开） | 下一次生成 / 下一次请求 |

`deco`（装饰）不承载任何业务语义：它只影响"页面看起来怎样"。开这个独立段而不是把
挂件参数塞进 `site`，是因为装饰会越来越多（背景、边框），而每开一段都要在注册表里
补一项——**具名化**让这份成本收成一处。`image_gc` 是 #139 引入的孤儿图回收段（此后 `sms` 由手机号登录那一批插在 `oauth` 之后加入、
`content_filter` 在内容过滤改造中加入、`captcha`（[ADR-0033](../adr/0033-captcha-configurable-and-redis-store.md)）在本轮加入，段数一路加到现在的十二段），此前只在库里有默认值与读路径；#139 之后它也有具名 HTTP 出入口。

`content_filter`（第 11 段，[ADR-0032](../adr/0032-content-filter.md)）**没有公开读端点**：只有
`GET /site/admin/content_filter` 与 `PUT /site/content_filter`（管理员）。理由是词表本身就是「不能让外部拿到」的数据，
而 `site` 段有匿名可读的 `GET /site/site`。段内校验在保存期做（词条非空、档位只有 `block` / `watch`、类目只有七类），
引擎在保存后按新词表**原子重建**（重建失败保留旧词表并记 error，不清空）。

`captcha`（第 12 段，[ADR-0033](../adr/0033-captcha-configurable-and-redis-store.md)）同样**没有公开读**：只有
`GET /site/admin/captcha` 与 `PUT /site/captcha`（管理员）。它只承载「图长什么样、多久失效、填错说什么」——驱动（`string` 字符型 /
`math` 算术型 / `digit` 纯数字）、图片宽高、字符数、字符集、噪点、三种干扰线（三个布尔，不暴露库的 `2` / `4` / `8` 位掩码）、
背景色、有效期 `expire_seconds`（60–3600，同时是存储 TTL）与失败文案 `fail_message`（≤80 字符，空串用默认「图形验证码错误」），
纯数字型另有 `max_skew` / `dot_count`。
保存期的口径是**越界即拒绝**（`site.captcha_invalid`，文案点名哪个字段越什么界，经 `apperr.NewWithMessage` + `res.FailWithValidError`
显示给后台）；**`0` 与空串的语义分两类**：只有 `width` / `height` / `expire_seconds` / `length` 的 `0` 是「没填」、回落默认值；
`noise_count` / `max_skew` / `dot_count` 的 `0` 是合法值（不放噪点 / 不倾斜 / 不放点）。**不适用字段按驱动清零**，范围是
`length`（算术型，题目固定两位数）、`source` / `bg_color` / `noise_count` 与三个干扰线开关；`max_skew` / `dot_count` **保留原值**
（清零会让 GET→PUT 往返把 0.5 变 0，运营切换驱动后还会看到与自己填的不一样的值）。
「哪些入口要验证码」**也在这段**（票 481 把它们从 `site.login` 拆进来了）：总开关 `captcha` 之外有**四个**入口闸门
`captcha_login` / `captcha_email_verify` / `captcha_phone_verify` / `captcha_register`。拆进本段而不是留在 `site.login` 的理由：
它们与"图片长什么样、多久失效"是同一件事的两面，分住两页时想只给发码加验证码要翻半页表。
**读者站不读本段**（本段含运营参数、只有管理端能读），它读公开只读端点 `GET /api/site/login_capabilities`：
该端点把总开关与四个闸门**合取**后只回布尔位（`captcha_required.{login,email_verify,phone_verify,register}`），
不含任何图片参数与凭据。前端不再自己 `&&` 一次总开关 —— 每个调用点各与一次，漏一处就会渲染出一个永远不被校验的输入框。
`captcha_register` 只挂专门的注册路由
`POST /users/email/register`（图形码在邮箱码之前）；手机号注册与登录共用 `POST /users/phone`，请求体层面分不出注册还是登录，
所以那条通道的验证码只挂在发码那一步（`captcha_phone_verify`）——这是设计约束不是遗漏。
答案存 Redis（键前缀 `blogx:captcha:`，TTL 每次生成现读 `expire_seconds`，校验用 `GETDEL` 原子取删，实现「答对一次即作废、不可重放」）。
降级只在**装配期**：`infra.Redis == nil` 时用带 TTL 的 `TtlMemoryStore`（同样现读 TTL、同样一次性）并打 warn；运行期 Redis 抖动
**不自动降级**，生成接口只回「验证码生成失败，请刷新重试」并记日志（接口匿名，不能把内部错误原文透出去）。
`GET /api/imagecaptcha` 回显 `expire_seconds`，读者站据此定时换图（有效期 − 5s、下限 10s）。

`ai` 段的每日额度（`daily_limits`，ADR-0028）与第 12 段的 `captcha`（[ADR-0033](../adr/0033-captcha-configurable-and-redis-store.md)）是**保存期拒绝非法值**的两处配置：
前者七个字段都是「0 合法（=不限）、负数与 >9999 一律 400」，后者是「0 / 空串回落默认（其中 `noise_count` / `max_skew` / `dot_count` 的 `0` 是合法值）、越界一律 400」；其余数值配置（私信限流、
投稿配额）沿用「越界回落到默认值」的口径。理由是 0 在这里有明确的业务含义，静默回落会把"我不想限制这个场景"改写成"给它一个数字"；
而验证码的越界值是安全参数（图片撑爆布局、有效期给出爆破窗口、字符集只剩一个字符），静默接受等于静默削弱防护。本票只有挂件子块 `deco.charm`：总开关 `enable`，
以及十二个数值参数 —— 站标尺寸 `logo_size`（px，15–70）、挂绳长度 `rope_length`（px，40–240）、
节点数 `segments`（节，4–30，计数）、描边起始宽度 `line_width`（px，1–6，收尾固定为起始的 0.6 倍）、
重力 `gravity`（px/s²，400–4000）、每步阻尼 `damping`（无量纲，0.9–1）、距离约束刚度 `stiffness`
（无量纲，0.2–1）、静止摆动频率 `idle_sway_hz`（Hz，0–1.5）、
静止摆动幅度 `idle_sway_amp`（px/s²，0–40）、帧率上限 `fps_cap`（fps，30–160）、
指针端偏移 `pointer_offset_x` / `pointer_offset_y`（CSS px，整数，每轴 -24–24，**允许负值**）。
`segments` 与 `fps_cap` 是计数：前者先四舍五入再夹到边界，后者先夹边界再取整
（160.6 得到 160 而不是 161）；指针端偏移同样是整数（先夹到 -24–24 再取整）；
`line_width` 钳位后保留一位小数。

`damping` 的上限是 `1`：1 表示每个固定步长后速度完全不衰减，摆动会靠重力继续
来回、**可能持续振荡**（后台文案必须写明这一点）。大于 1 才会逐步放大速度、
越甩越大，所以越界值仍然钳回 1；默认值保持保守的 `0.99`。

`idle_sway_amp` 与 `idle_sway_hz` 把 0 当作合法值：任一为 0、或系统开启「减少动态」时
读者站在链收敛后**停帧**；两者都大于 0 时循环常驻。挂件只有一条 `requestAnimationFrame`
调度（原先按"指针是否活跃"切换帧率的自适应降速已删除），每秒画几次由 `fps_cap` 门控：
默认 60、区间 30–160。
它只管"每秒画几次"，不影响绳子手感 —— 物理仍按 1/120s 固定步长按真实时间推进，门控
挡掉的帧不推进物理，到点那一帧补进真实流逝的时间。因此 `fps_cap` 是**上限而不是保证**：
高于显示器刷新率时等价于"每帧"（160 档在 60Hz 屏上就等于不限），高刷屏上的实际帧率落在
刷新率的整数分之一。下限 30 由物理截断决定：33.3ms 一帧对 0.05s 的累加器上限还留 16.7ms
余量；20 档一帧恰好 50ms、余量为零，任何迟到都会被丢弃而让绳子慢了。弧垂没有单独参数，
它来自真实松弛（绳长 `rope_length` 减去指针到站标的实际距离），调大 `gravity`
不会加深弧垂。

**指针端偏移**（`pointer_offset_x` / `pointer_offset_y`，CSS px、整数、每轴 -24–24，默认 `3/3`）：
负值表示往左上偏，`0` 是合法取值（指针端正好压在热点上）；库里缺这两个键时钳出来就是 `0`，
默认种子给的是 `3/3`。偏移只在物理层换算一次，渲染层不得再单独偏一次，否则弧垂与张力会算在
错的原点上。指针端与偏移的**概念定义**见 [GLOSSARY · 挂绳](../../GLOSSARY.md)，这里只列配置事实。

**后台表单的双输入**：`deco.charm` 的每个数值参数同时提供滑块与数字输入框，两者读写
同一个表单字段 —— 拖滑块会立刻改数字，键入数字会立刻挪滑块。数字框是可绕过的
（粘贴、devtools、旧页面），所以提交前按元数据再钳一次；越界/空值/负数/NaN 被夹回
或回落默认时，行内会给出一句可见提示（合法输入后提示消失），而不是静默改数。

这一段在**写入路径上钳位**：越界钳到边界、缺省补默认值、NaN/非法值回落默认，
**不报错**（`conf.Deco.Normalize()`，在 `app` 层的 `UpdateDeco` 里调用）。理由：管理员改一半
被 400 打回只会让他猜哪里错了，而钳位保证库里永远存不下发散值。读者站与后台各自再做一次
同样的钳位，作为最后一道防线。

钳位规则按失效模式分四类：**正数区间**（0 与负数回落默认）、**非负区间**（0 合法，
表示"关掉轻晃"）、**允许负数的区间**（夹 `[min, max]`、NaN/±Inf 回落默认、`0` 与负数都是
普通值 —— 第四条规则，指针端偏移走这条；前两条都会把负偏移静默吃掉，所以不能顶替）、
**计数**（先取整或先夹边界再取整）。

邮件从 SMTP 换成腾讯云 SES 的原因不是偏好：SES 官方 SDK 的 `SendEmail` **只支持模板发信**，
模板已在控制台审核，代码里不可能被注入任意正文 —— 而验证码本来就只有一个模板。
四个场景（注册 / 重置密码 / 绑定邮箱 / 邮箱登录）共用同一模板，变量是
`action` / `code` / `timeout`。

---

## 六、后台页面：十二个配置段、十一个编辑域，一个例外

`frontend_admin/app/pages/site/` 下每个编辑域一个页面文件（`index.vue` 是站点域，
其余是 `ai.vue` / `mail.vue` / …），各自只挂载一个配置组件：
`SettingsSite` / `SettingsAi` / `SettingsMail` / `SettingsStorage` / `SettingsOAuth` /
`SettingsSMS` / `SettingsLog` / `SettingsUpload` / `SettingsDeco` / `SettingsContentFilter` /
`SettingsCaptcha`。组件本身不改名、不移动。

十二个配置段里目前**十一个**有后台编辑页（`frontend_admin/app/utils/siteSettings.ts` 那张清单：`site` / `ai` / `mail` / `storage` /
`oauth` / `sms` / `log` / `upload` / `deco` / `content_filter` / `captcha`）；唯一没有编辑页的是 `image_gc` —— 它已在注册表与
具名端点里，但生效值仍由默认种子与回收任务读取（展示开关归 #284）。
`SITE_SETTINGS_SECTIONS` 因此是「后台编辑域」的清单，不是全部十二段的清单。

路由由 URL 决定（`/site` + `/site/{域}`），刷新停留在当前域、链接可分享。
菜单子项从 `frontend_admin/app/utils/siteSettings.ts` 的 `SITE_SETTINGS_SECTIONS`
派生 —— 这份清单同时是路由、菜单与页面文件的对账来源。

**分段口径**（票 481 起，见 [ADR-0029](../adr/0029-admin-nav-three-levels-and-site-split.md)）：字段按**通道**归属。
改段结构时跑一次 `-migrate-runtime-config`（默认只读、`-apply` 才写、物理删除旧键），
**然后必须重启服务**：CLI 是另一个进程直写库，运行中的进程持有启动期载入的缓存，不重启就会
"库里已搬好、接口还在按旧值回答"。以下为分段细节：
`site.login` 只剩「用户名密码登录开关 + 登录失败限流」两项，其余各自回到自己的段 ——
邮箱登录/注册与发码限流进 `mail`、手机号登录与发码限流进 `sms`、QQ 开关进 `oauth`、
图形验证码总开关与四个入口闸门进 `captcha`。页面随之变成「用户操作 → 登录设置」与
「验证码与通知 → 邮件 / 短信 / 图形验证码」，同一张表里的数字只写一个段，
不再出现"改邮件要动站点配置"。

`site.login` 仍然**不是独立段**（它是 `site` 的子对象），所以它和站点基础信息放在
**同一个页面、同一次保存**里 —— 两个组件各自读写整段 `site` 会互相把对方刚保存的值
覆盖回去（A 存标题时带着旧的登录开关，B 存开关时带着旧的标题）。这一点没有变。
图形验证码的**四个**入口闸门与总开关现在住在 `captcha` 段里（与"图长什么样、多久失效、填错说什么"同段、同页），
它们不再公开可读：读者站改读公开只读端点 `GET /api/site/login_capabilities`（见 §五 的 captcha 段说明）。
`captcha_register` 只对 `POST /users/email/register` 生效（图形码在邮箱码之前）；手机号注册与登录共用 `/users/phone`，没有独立闸门，
验证码留在发码那一步（`captcha_phone_verify`）。

请求/响应形状（十二段具名契约，理由与「八组路由 + DTO」否决为何被推翻见 [ADR-0020](../adr/0020-config-section-registry-and-named-sections.md)）：

| 方向 | 形状 | 契约里是什么 |
| --- | --- | --- |
| 管理读 | `GET /site/admin/<段名>` | `kernel.Envelope[SiteSection<Name>Response]` —— 每段自己的字段级 schema |
| 写 | `PUT /site/<段名>` | `SiteSection<Name>Request` —— 绑定时就是该段的强类型 |
| 公开读 | `GET /site/site`、`GET /site/deco` | 与同段具名响应同形（`deco` 无敏感字段） |
| 公开读（跨段聚合） | `GET /site/login_capabilities` | 只回布尔位：四条登录通道是否可用、四个入口要不要验证码（总开关已合取）。用来替代"读者站读公开 `site` 段拿登录开关"那条老路 —— 拆段后那些开关住在含凭据的段里 |

参数化 `/site/{name}`、`/site/admin/{name}` 与 `kernel.SiteConfigData = map[string]any`
自由键值块已整体退场。前端类型从各自生成的 `openapi.d.ts` 派生（`RequiredSchema<...>`），
不再手写视图模型；`site-runtime-config-parity` 门禁改为编译期类型对账，不再逐字段解析
Go `json` tag / TS 键。审计仍是 `runtime_config_update` + `TargetID=段名`，由具名 handler 写死。

### 6.1 一个真实的类型陷阱（实测数据）

七个组件的初版都写成 `const config = ref<T | null>(null)` + 模板 `v-if="config"`。
`nuxi typecheck` 报 **35 条 `TS18047: 'config.value' is possibly 'null'`**，集中在
`v-model` 上，且**只有每个作用域里的第一条 `v-model` 不报**。

原因是 vue-tsc 生成的双向写代码（`config.value.x = $event`）会让 TS 在第一次属性赋值后
丢弃 `config.value` 的窄化。改成"非空初值 + `loaded` 门控"后归零：

```ts
// 初值只是占位：表单在 loaded 之前不渲染，这些字段值不会被看到。
const config = ref({} as MailRuntimeConfig)
const loaded = ref(false)
```

同一次还修掉了另一个小问题：加载失败时原来一直显示"配置加载中"（因为 `v-if` 恒假），
现在按 `loading` 区分"加载中 / 加载失败，刷新页面重试"。

---

## 七、首次初始化闸门

**库里没有管理员时**，`/setup` 才开放。判断只 `SELECT ... WHERE role = RoleAdmin`：

- **不看 `status`**：被禁用/待审核的管理员也算"已经初始化过"。否则一个停用的管理员账号
  会让闸门重新开放，等于任何人可以再建一个管理员。
- **创建时强制覆盖** `Role = RoleAdmin`、`Status = StatusActive`：请求体里的 role 一律忽略，
  否则"第一个管理员"可以被指定成普通用户，闸门下次仍然开门。
- 复用 `Create` 的校验（用户名唯一、密码强度、邮箱查重），只跳过权限检查 —— 这条路径
  本来就没有登录态。
- 路由挂在 `SetupRouter`，**没有鉴权中间件**（还没有账号可登）；安全性由服务层闸门保证，
  `SetupAlreadyDone` 错误码在第二次调用时返回。

不做 CLI 建管理员的原因：容器里没有交互式终端，`docker exec` 建号要求部署者记住一条
与项目无关的命令；而"第一次打开后台 → 设置密码"是任何 CMS 的默认心智。

---

## 八、固有代价（不粉饰）

1. **契约是破坏性变更**。每段各有具名端点与具名形状，旧参数化端点与自由键值块整体下线；
   仍按 `/site/{name}` 调用的客户端会 404，两个前端的派生类型必须同批重生成。三份契约产物
   （`backend/docs/swagger.json` 与两个 app 的 `app/types/openapi.d.ts`）由生成器同批产出，
   条目数基线按实测登记在 `scripts/contract-structures.json`（当前 174/218/413），
   判据四文件零改动。当初「拆成八组路由 + 八个 DTO」的否决理由与推翻经过见
   [ADR-0020](../adr/0020-config-section-registry-and-named-sections.md)。
2. **密钥明文入库**（§3.4）。它不会比 `.env` 更安全，只换来"改完即生效"。
3. **有些字段提交了也不生效**。`log.app` / `log.dir` / `log.wal_dir` / `log.stdout_format`
   是进程级配置，`UpdateLog` 会把它们**覆盖回当前值**。UI 上必须做成只读并写明原因，
   否则会被当成 bug。为什么不让改：改了 `dir` 而清理任务仍按旧目录算窗口，等于日志
   无人清理；改了路径在容器里不存在，写入直接失败——**连记录这次失败的日志也一起没了**。

---

## 九、这一轮的实际改动量

| 项 | 数量 |
| --- | --- |
| 删除的 `BLOGX_*` 环境变量 | 52（compose / 两个 env 模板 / `.envrc.example` 同步） |
| `settings.yaml` 删掉的业务段 | 4（`upload` / `email` / `qq` / `qiniu`） |
| `conf.Config` 删掉的字段 | 6（`Upload`/`Site`/`Email`/`QQ`/`QiNiu`/`AI`） |
| 新增/改写的配置段类型 | `conf.Mail` 新建；`conf.Logrus` 补 11 个 json tag |
| 后台编辑域 | 8 个页面 + 8 个组件（当时）；配置段现在是十二段，见 §五 / [ADR-0020](../adr/0020-config-section-registry-and-named-sections.md) |
| 新增接口 | 2 个 setup 接口；配置读写现为十二段具名 `GET /site/admin/<段名>` / `PUT /site/<段名>`（原参数化 `GET /site/admin/{name}`、`PUT /site/{name}` 已退场） |
| 修复的既有缺陷 | 3（软删除行撞 `name` 唯一索引 / 重启后站点配置被重置 / 默认值回退成全零） |

`settings.yaml` 现在只剩进程级配置。业务默认值只有一个来源
（`site_default_settings.yaml`），不再有两份默认值互相打架。






