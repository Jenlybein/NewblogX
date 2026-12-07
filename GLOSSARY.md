# blogx 领域词汇表

本文件是本仓库**术语的单一权威**：文档、代码注释、评审意见与 engineering skills 都使用这里的写法，不要漂移到同义词（尤其是各词条 `_Avoid_` 里列的旧名）。

词条只回答"这个概念是什么、代码里在哪"。查"为什么这么设计、否掉了什么、代价是什么"去 `docs/adr/`（ADR-0001 起，一条决策一个文件；编号连续，历史旧稿查 git），不在这里。

---

## 一、架构与模块

**合成根（Composition Root）**：
唯一允许 `new` 具体实现、把所有端口与适配器接线起来的地方。
位置：`backend/cmd/server/main.go`；模块内的装配函数叫 `wireXxx`（`internal/<模块>/adapter/wire.go`），`main` 只负责连线。

**端口（Port）/ 能力接口**：
由**使用方**定义、只暴露用得到的方法的窄接口（每个 1–3 个方法），取代把 `*gorm.DB` 层层装箱的传递方式；实现方不得反向定义。
位置：`internal/<模块>/app/port.go`（跨模块与外部能力）、`internal/<模块>/domain/port.go`（仓储）；例：`ArticleGate`、`DiggCounter`。
易混：端口与能力接口是同一概念的两个叫法，不要另造"服务接口""依赖包"。
_Avoid_: `Deps`（含 `type Deps struct`，archcheck R2 直接拦）、Service Locator。

**垂直模块（domain / app / adapter）**：
每个业务模块自包含的三段目录：`domain`（实体、值对象、不变量）、`app`（用例编排与事务边界）、`adapter`（HTTP 与持久化都算适配器），依赖单向 `adapter → app → domain`。
位置：`backend/internal/<模块>/`，样板是 `internal/article/`。
_Avoid_: v1 的水平目录 `api/` / `service/` / `repository/` / `models/`（已不存在，禁止往里加文件）。

**kernel**：
跨模块共用的值对象与契约类型包，只放 ID、分页、错误码等**零业务规则**的内容，可被所有模块 import。
位置：`backend/internal/kernel/`（`ctype`、`page`、`enum`、`envelope.go`）。
_Avoid_: `models/`（v1 的共享持久化模型包，已删除；row 结构现在归各模块 `adapter`）。

**UnitOfWork**：
事务契约：把"一个事务里要做的事"包成 `WithinTx(ctx, fn(ctx, Repos) error)`，事务边界在 app 层，`Repos` 由 app 定义。
位置：`internal/<模块>/app`；domain 与 app 都不得出现 `*gorm.DB`。
易混：是 v1 `TxManager` 的演进形态，不要再用旧名。

**outbox（事务型发件箱）**：
领域事件先与业务写在同一个事务里落库，再由中继异步投递，保证"业务写成功则事件不丢"。
位置：表 `outbox_event_models` + `backend/internal/platform/cdc/outboxrelay`；跨模块"写副作用"必须走它。
_Avoid_: 在 handler 里裸起 goroutine 发事件（v1 做法，已废）。

**safego**：
唯一允许起 goroutine 的入口（内部 recover + 结构化日志）；裸 `go` 语句由 archcheck R7 拦下。
位置：`backend/internal/platform/safego`。

**apperr（错误码）**：
应用错误码包：`Code` 用"领域.语义"命名（如 `article.not_found`），按领域文件（`codes_*.go`）在唯一目录 `catalog` 中紧邻声明 `Code`、`ProtocolKind` 与中文文案；调用点只写错误码，判分支用 `CodeOf` / `IsCode`，HTTP 适配器统一经 `res.Fail(err, c)` 出口。
位置：`backend/internal/apperr`、`backend/internal/platform/http/res`；archcheck R8 拦 `errors.New("中文")` 与 `internal/*/adapter/http/` 内的 `res.FailWithError` / `res.FailWithValidError`。
_Avoid_: 按中文字符串匹配错误分支（改一个字就断）；在 HTTP 适配器里绕过 `res.Fail` 调 `res.FailWithError` / `res.FailWithValidError` 或自建 `fail()` 包装。

**零 DDL（零 DDL 硬约束 = 只做加法：允许新增表 + 允许补列）**：
不做**破坏性**的既有表结构变更（列名、类型、列顺序、删列全禁）；允许 `CREATE TABLE IF NOT EXISTS` 新建表，也允许给既有表**补列 / 补唯一索引**——但补列必须登记在 `backend/internal/platform/mysql/ddl/migrate.go` 的 `columnAdditions`，由 `-db` 幂等执行（先查 `information_schema` 再决定是否 `ALTER`）。这样做的原因还是 **CDC 按列名解析 binlog 行**（ES 文章投影与 image-ref 两条链路都从行快照按列名取值，不是只有 ES 投影）：改名 / 改类型 / 删列会让同步静默错位，而在末尾补一个 NULL 列不会。
例外边界：**新建表**必须由一条 ADR 指名立项，并走 `schema.sql` + testkit 三处登记。私信模块唯一经 ADR 指名新增的表是 `chat_block_models`（[ADR-0018](./docs/adr/0018-chat-dual-channel-http-write-ws-notify.md)）；通用取景表 `picture_crop_models` 曾立项、已随取景退场物理下线。补列通道（登记表 + `-db` 幂等执行，首个登记项 `user_models.phone`）的权威口径见 [`docs/architecture/overview.md` §六 A1](./docs/architecture/overview.md)；**当前没有任何登记例外**。
位置：硬约束 A1，见 `docs/architecture/overview.md` §六、`README.md` §11.3 与 §十三；新增表仍走 `schema.sql` + testkit 三处登记。
_Avoid_: 把"迁移"理解成 AutoMigrate（本项目不做运行时结构推导）；把"允许新增表"读成"允许重建既有表"；把"允许补列"读成"允许改名 / 改类型 / 删列"；把已下线的通用取景表当作现行登记例外；把"没有登记例外"读成"不允许新增表"（新建表只需 ADR 指名，不是例外）。

---

## 二、契约与类型

**契约（OpenAPI 契约）**：
后端注解生成的 `backend/docs/swagger.json`（OpenAPI 3.1），是三个应用之间**唯一**的耦合点；两端前端类型全部从它派生。
位置：`cd backend && make openapi` → `backend/docs/swagger.json` → 两端 `app/types/openapi.d.ts`。
_Avoid_: 手写 openapi 文档（v1 的 14,462 行已删除）。

**swag 注解 / `make openapi`**：
handler 上的 `// @Summary` / `@Param` / `@Success` 注释是契约的唯一来源；`make openapi` 用 swag v2 加 `--v3.1` 直出 OpenAPI 3.1。
位置：`backend/Makefile` 的 `openapi` target、`internal/*/adapter/http/`。
易混：验证生成成功不能只看 exit code——注解里写 `map[string]any` 时 swag 会静默跳过整份写入，退出码仍是 0。

**openapi.d.ts**：
`openapi-typescript` 在构建期从 `backend/docs/swagger.json` 确定性派生的 TS 类型文件，**不入库（已写入 `.gitignore`，由 `scripts/check-contract-types.mjs` 守卫禁止追踪）**、禁止手改、禁止跨 app 共享（[ADR-0003](./docs/adr/0003-generated-contract-single-source.md)）。
位置：`frontend/app/types/openapi.d.ts`、`frontend_admin/app/types/openapi.d.ts`；`postinstall` 仅在契约存在时自动生成（保护 Docker 依赖层），开发/构建/lint/typecheck/test 脚本显式前置强制派生，亦可手动执行 `pnpm openapi:types`。

**Envelope[T]**：
统一响应外壳 `{code,msg,data}`，**只用于 `@Success` 注解**，业务代码不要拿它构造响应。
位置：`backend/internal/kernel/envelope.go`；注解写法 `kernel.Envelope[kernel.ListData[http.XxxItem]]`。

**data 载荷（ListData / HasMoreListData / EmptyData）**：
三种 data 形状，必须按 handler 实际调用的 helper 选：`OkWithList`→`{list,count}`、`OkWithHasMoreList`→`{list,has_more}`、`OkWithMsg`→`{}`；十二段运行时配置各有具名形状，不再使用自由键值块。
位置：`backend/internal/kernel/envelope.go`。
易混：`ListData` 与 `HasMoreListData` 用错就是契约撒谎——前端读 `has_more` 恒为 `undefined`，编译器一句提示都没有。

**contract.ts 三层工具（Schema / RequiredSchema / Nullable / OptionalFields）**：
前端消费契约的正解：请求体用裸 `Schema<K>`，响应用 `RequiredSchema<K>`（递归去可选），后端会返回 null 的用 `Nullable<T,K>`，可能整个缺席的用 `OptionalFields<T,K>`。
位置：`frontend/app/types/contract.ts`、`frontend_admin/app/types/contract.ts`。
_Avoid_: 退回手写 API 类型——`api.ts` 里每个手写类型都必须能回答"为什么契约里没有它"。

**可空性三态**：
Go 字段三种写法对应三种 TS 表达：`T`→`T`、`*T`→`T | null`、`*T`+`omitempty`→字段整个不出现。
位置：契约硬约束 B6；`README.md` §七。
易混：只用 `RequiredSchema` 会把第三态逼成"必须编造一个值"，加载失败时的兜底对象直接编译不过。

**ctype.ID**：
ID 语义字段的唯一类型，底层是 string（JSON 里就是字符串，不会丢精度），需要数值时显式 `.Uint64()`。
位置：`backend/internal/kernel/ctype/id.go`；archcheck R12 拦裸整型 ID，基线 0。
_Avoid_: 裸 `uint64`/`int64` ID 字段、`ID(123)` 构造（用 `NewID`）、直接拿 ID 比大小（`"10" < "9"` 成立）。

**DTO（Req / Resp / Query）**：
跨网络传输的请求/响应结构，后缀固定，放模块 `adapter` 内，不进 domain。
位置：`internal/<模块>/adapter/dto.go`、`adapter/http/dto.go`；命名规范 A8。
_Avoid_: `article_types.go` 这类混杂命名的类型文件（v1 反例）。

**枚举别名（kernel/enum）**：
同一套状态值只在一处声明词表，其他模块引用别名而不是重新声明一份（否则契约会印出被收窄的单值枚举）。
位置：`backend/internal/kernel/enum/`，如 `kernel/enum.ArticleVisibilityStatus`。

---

## 三、配置分层

**配置三层**：
进程级（`settings.yaml` + 环境变量）→ 业务默认值（`site_default_settings.yaml`）→ 运行时配置（`runtime_config_models` 表）；判据一句话："改它会不会影响进程怎么跑"。
位置：`docs/architecture/configuration.md` §二、`README.md` §五。

**进程级配置**：
必须在启动前就知道的值（监听地址、DB/Redis/ES/ClickHouse、JWT、日志目录、CDC 位点目录），改了要重启，走环境变量与 `settings.yaml`。
位置：`backend/config/settings.yaml`、`deploy/compose/production/env.example`；`BLOGX_*` 现在只剩这一类。
_Avoid_: 把邮件 / AI / 对象存储 / QQ 登录等业务配置塞回环境变量（52 个已删）。

**业务默认值（site_default_settings.yaml）**：
站点业务配置的唯一默认值来源，全是字面量（没有 `${VAR}`），只在库里还没有该段时灌入。
位置：`backend/config/site_default_settings.yaml`。
_Avoid_: 在代码里再写一份默认值（两份默认值会互相打架）。

**运行时配置（runtime_config_models）**：
管理员在后台改、下一次请求即生效的配置；表结构是 `(name, payload)`，**一段一行完整 JSON**。
位置：表 `runtime_config_models`；十一段 `site/ai/mail/storage/oauth/sms/log/deco/image_gc/content_filter/captcha`（原 `upload` 段已随 #418/#422 并入 `storage` 退场），由 `backend/internal/platform/config/registry.go` 的 `sectionRegistry` 一处登记（含各段密钥字段元数据 `Secrets`），漏登记在写库前失败（[ADR-0020](./docs/adr/0020-config-section-registry-and-named-sections.md)）。写路径收口为 `RuntimeConfigService.Mutate`（写锁保护的原子读-改-写，支持单事务多段原子落库，站点模块通过两方法窄端口 `Snapshot` + `Mutate` 消费）。`mail` / `sms` 两段各自收住**一条通道**的凭据与它的登录开关、发码限流、码有效期；`captcha` 段收住图形验证码的渲染参数与总开关、入口闸门（[ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md) 按通道拆开，`site.login` 只剩登录失败限流与 `username_pwd_login`）。`content_filter` 与 `captcha` 两段都没有公开读，只给后台具名端点读写；拆出去的那些开关改由公开只读的 `GET /api/site/login_capabilities` 提供布尔（见 十五、登录能力面）。
_Avoid_: 旧表 `runtime_site_config_models`（已无代码读）、列化存储（零 DDL 下每加字段都要改表 = 不可行）、参数化 `/site/{name}` 与 `map[string]any` 自由键值块（已退场，十一段各有具名响应/请求形状）。

**图形验证码（image captcha）**：
登录 / 发码 / 注册表单上那张要人读的小图，用来挡脚本撞库与短信刷量（短信按条计费，刷量是真花钱）。它由三块拼成，位置各不相同：
- **渲染、时效与文案参数**在第 12 段运行时配置 `captcha`（`GET /site/admin/captcha` / `PUT /site/captcha`，**没有公开读**）：驱动（`string` 字符型 / `math` 算术型 / `digit` 纯数字）、图片宽高、字符数、字符集、噪点、三种干扰线三个布尔、背景色、有效期 `expire_seconds`、失败文案 `fail_message`（≤80 字符，空串用默认「图形验证码错误」）；纯数字型另有 `max_skew` / `dot_count`。归一化把该驱动用不上的字段清零（`length` 算术型 / `source` / `bg_color` / `noise_count` / 三个干扰线开关），但 `max_skew` / `dot_count` **保留原值**（清零会让 GET→PUT 往返把 0.5 变成 0）。
- **入口策略也在 `captcha` 段**：总开关加**四个**入口闸门 `captcha_login` / `captcha_email_verify` / `captcha_phone_verify` / `captcha_register`（默认全开）。它们不随段公开（该段无公开读），读者站要的那几个布尔由公开只读的 `GET /api/site/login_capabilities` 给出（见 十五、登录能力面）。是否校验 = 总开关 && 该入口闸门，四条入口各挂自己的 `CaptchaGate(scope)`；`register` 只挂专门的注册路由 `POST /users/email/register`（图形码在前、邮箱码在后）。手机号注册没有独立闸门：它与登录共用 `POST /users/phone`，请求体分不出注册还是登录，验证码只能挂发码那一步（`captcha_phone_verify`）。
- **答案存储**在 Redis（键前缀 `blogx:captcha:`，TTL 取当前 `expire_seconds`、每次生成现读），校验忽略大小写 + 去首尾空白、`GETDEL` 原子取删（一次性，不可重放）。降级只在**装配期**：`infra.Redis == nil` 时用带 TTL 的 `TtlMemoryStore`（同样现读 TTL、同样一次性）并打一条 warn；运行期 Redis 抖动不自动降级，生成接口只回「验证码生成失败，请刷新重试」并记日志。`GET /api/imagecaptcha` 回显 `expire_seconds`，前端按「有效期 − 5s（下限 10s）」定时换图。
默认字符集 `23456789ABCDEFGHJKMNPQRSTUVWXYZ` 去掉了易混的 `0/O/1/I/L`；保存时会去空白、去重复字符（旧默认值里 `H` / `I` / `J` / `K` / `L` 各有两处，重复 5 个字符让 40 个字符只剩 35 个可用）。归一化口径是「`0` / 空串回落默认、越界直接报错（`site.captcha_invalid`）」——例外是 `noise_count` / `max_skew` / `dot_count` 的 `0` 为合法值（不放噪点 / 不倾斜 / 不放点），不静默夹取（与 `deco.charm` 的「越界钳回边界」不同，验证码的坏值是安全参数而不是手感参数）。
位置：`backend/conf/conf_captcha.go`、`backend/internal/site/app/captcha.go`（归一化）、`backend/internal/platform/captcha/{driver.go,color.go,store_redis.go,store_memory.go}`（三驱动、背景色、Redis 与降级内存存储）、`backend/internal/platform/http/middleware/captcha_middleware.go`（闸门与失败文案现读）、`backend/app/wiring_http.go`（装配期选定存储）；决定见 [ADR-0033](./docs/adr/0033-captcha-configurable-and-redis-store.md)。
易混：它与「邮箱验证码 / 短信验证码」不是一回事——那两个是发到邮箱 / 手机的一次性数字（错误口径是 `user.captcha_invalid`），图形验证码是提交前要填的那道图片题；它与「内容过滤」也没有关系（过滤改文本，验证码拦脚本）。
_Avoid_: 把 `captcha` 段当成只有渲染参数（总开关与四个入口闸门也在这一段）；说"验证码图片参数写死在代码里"（已可配）；让读者站为了画验证码去读 `captcha` / `mail` / `sms` 段（那是含凭据的段，布尔一律走「登录能力面」）；再说「手机号注册漏了闸门」（它是设计约束，见 ADR-0033 决策 11）。

**Provider 闭包（现读）**：
消费点持有的是取值函数（`func() T`）而不是启动时的值快照，所以后台改完立刻生效。
位置：`internal/platform/config`；例 `middleware.Runtime.logConfig()`、`emailCodeBridge`、`qiniuStorage`。
_Avoid_: 把配置值拷进 struct 字段再长期持有（改完不生效，且是静默不生效）。

**深度合并（加字段零迁移）**：
读旧 JSON 补默认值的三条规则：`null` 不覆盖、两边都是对象则递归、数组整体替换。
位置：`backend/internal/platform/config/merge.go`。
_Avoid_: 数组逐元素合并（会变成"只增不减"，白名单删不掉）。

**SensitivePlaceholder（`"******"`）**：
出边界时密钥字段统一替换成的占位符；写回时占位符=不改、空串=真清除、其它字符串=覆盖。
位置：`config.SensitivePlaceholder`（`backend/internal/platform/config/effective.go`，站点领域以 `domain.SensitivePlaceholder` 导出别名）；所有含密钥字段统一声明在 `sectionRegistry.Secrets`，由 `MaskSecrets` / `ResolveSectionSecrets` 在读/写锁内统一派生。
_Avoid_: 把占位符原样写回库（密钥变成 `******`，下一次调用全部 401）；在业务代码里再手写一份密钥字段清单。

---

## 四、CDC 与同步

**CDC（change data capture）**：
MySQL binlog 驱动的异步同步总称；本项目有两条链路：文章搜索投影（MySQL→ES）与图片引用关系。
位置：`backend/internal/platform/cdc/`。

**river**：
MySQL binlog → ES 文章搜索投影的消费循环，进程角色 `-role=river`；它"假装成一个 MySQL 从库"读 binlog。
位置：`internal/platform/cdc/river/`；`river.Run()` 失败只登记 health，不崩进程。
易混：river 是消费循环，canal 是它底下的 binlog 客户端，两者不是同一个东西。

**canal / canalbase**：
基于 go-mysql 的 binlog 客户端封装，负责连主库、解析位点、冷启动时做全量转储。
位置：`internal/platform/cdc/canalbase/`。
易混：`-role=river` 起的是消费循环；canal 只是其中一层，不要在讲"同步死没死"时混用。

**全量转储（dump）**：
canal 冷启动时用 `mysqldump` 把现有数据按 INSERT 重放一遍，让投影从空索引追平；`skip_master_data=false` 才会带上 binlog 坐标。
位置：dump wrapper（镜像内，转发前摘掉 `--skip-opt`）；另有一条 CLI 全量回填 `-es -s article-sync`。
_Avoid_: 用包名判断 dump 客户端来源（alpine 上 `apk add mysql-client` 装到的是 MariaDB 客户端，dump 会 exit 2）。

**位点（master.yaml）**：
river 记录在 `/app/var/master.yaml` 的 binlog 进度；删了会从头重扫，轻则重复同步、重则把旧数据覆盖回去。
位置：宿主机的 `deploy/state/api/var/`（备份必带）。

**投影（projection）**：
把 binlog 行按主键回库重读、重算成 ES 文档或引用记录的动作（不是"把这一行复制过去"）。
位置：`internal/platform/cdc/river/article_search_projection.go`、`projection_replay.go`。
_Avoid_: 配置驱动的"通用规则同步"（ADR-0009 已删除；新增一张表要走三步代码登记）。

**outbox 中继（outboxrelay）**：
扫描 outbox 表把领域事件投递给消费方，失败按退避重试、耗尽后落死信。
位置：`internal/platform/cdc/outboxrelay/`；`-role=api` 也会起它。

**image-ref（图片引用 river）**：
维护"哪个业务对象引用了哪张图"的监听器，供图片引用统计与清理使用；进程角色 `-role=image-ref`。
位置：`internal/platform/cdc/imageref/`。

**引用账本**：
`image_ref_models` 中"哪张图被谁引用"的明细行集合，由 image-ref 从 binlog 维护。
是**明细行**而不是计数：没有引用数字段，"被引用几次"要按 `image_id` 反查行数。
引用靠**从 URL 反解 `object_key`**建立，因此只覆盖"以图片存储前缀开头"的 URL；引用源目前是文章正文/封面、轮播封面、收藏封面、用户头像四类。
易混：账本**不是**图片表 `image_models` 的字段，它是独立的一张表。

**孤儿图**：
判定结果，指"`image_models` 里存在、但没有任何引用账本行指向它"的图。
不是 `image_models.status` 的一个值——状态里的"审核中/封禁"来自存储侧审核，与本判定无关。
典型成因：编辑器上传后未保存文章、文章创建失败、正文删掉图引用。
易混：与"零引用"不是一回事——账本可能漏记（CDC 有死信、引用靠 URL 反解），所以判定孤儿不等于确认无人使用。

**死信（cdc_dead_letter）**：
同步重试耗尽后留下的证据行，只有 `pending`（还没补上）与 `resolved`（已人工补上）两个状态。
位置：表 `cdc_dead_letter`、`internal/platform/cdc/deadletter/`。
_Avoid_: 增设 `replaying` 中间态或 `gave_up` 状态（刻意没有，理由见 ADR-0008）。

**DLQ 重投（replay）**：
人工触发的死信补救：取记录 → 分派执行器 → 更新状态 → 写回放日志；"不支持"（`ErrUnsupported`）与"这次失败"是两种不同结果。
位置：`internal/platform/cdc/dlq/service.go`、`POST /logs/dead-letter/replay`。
易混：失败 = 仍 `pending` 且 `retry_count+1`（红色"失败"，可以再点）；不支持 = 状态与 `retry_count` 都不动（橙色"不支持重投"，再点一百次也一样）。
_Avoid_: 自动重投（定时扫 pending；死信多半是"改之前必然失败"，自动重投只会把 ES 打热）。

---

## 五、质量与门禁

**门禁（scripts/check.sh）**：
本地一键门禁（后端 + 集成 + 两端前端 + 门禁自检），口径必须与 CI 一致；跑过它等于本地结论与 CI 一致。
位置：`bash scripts/check.sh [all|backend|frontend|gates]`，开关 `BLOGX_FAST` / `BLOGX_NO_CACHE` / `BLOGX_SKIP_INTEGRATION`；具体命令不写在这里，见「门禁清单 / 门禁 runner」。

**门禁清单 / 门禁 runner（scripts/gates/）**：
门禁清单只有一个来源 `scripts/gates/gates.json`；本地门禁、持续集成、门禁自检三处都经 `node scripts/gates/run.mjs` 调同一批命令，工具版本与公共安装步骤经 `scripts/gates/install.mjs` 读 `scripts/tool-versions.env`。
位置：`scripts/gates/`（`gates.json` / `run.mjs` / `install.mjs` / `tools.mjs` / `registry.mjs`）；加一道门禁只改 `gates.json` 一处，并登记它对应的演练节号。
_Avoid_: 在 `check.sh`、`ci.yml`、`verify-gates.sh` 各写一遍命令或版本字面量（口径必然漂移，且加一道门禁要改三处）。

**archcheck**：
Go AST 实现的架构守卫，替代会"永真通过"的 PowerShell 正则守卫；规则 R1–R13，每条有 ID 与 slug（其中 R13 `id-no-lex-compare` 经 `go/types` 禁止对 `ctype.ID` 直接字典序比较）。
位置：`backend/tools/archcheck/`（`rules.go`、`rules_id.go`、`rules_id_compare.go`）；flag `--mode=error|warn`、`--rule`、`--max-violations`。
_Avoid_: 用 grep/正则匹配符号名做架构检查（别名与换行能绕过，且 CI 跑不了 PowerShell）。

**棘轮（--max-violations）**：
存量违规基线，只准减不准增；基线数字只在 `scripts/arch-baseline.env` 定义一次，经门禁清单里的 archcheck 门禁由 runner 读一次并填进命令。
位置：`scripts/arch-baseline.env`（当前 0），消费方是 `check.sh`、`verify-gates.sh`、`.github/workflows/ci.yml` 三处共用的 `node scripts/gates/run.mjs --group backend`。
_Avoid_: 把基线数字写死在别处（曾出现"本地降到 0、CI 还停在 250"）。

**规则自检（rules_test.go）**：
每条 archcheck 规则都必须能在"人造违规"上报错，否则说明这条规则失效。
位置：`backend/tools/archcheck/rules_test.go`；新增规则必须同时补人造用例。

**门禁自检（verify-gates.sh）**：
主动注入违规来证明每道门禁真的会红（14 道 canary），而不是永远绿；开跑前先核对「清单里的每道门禁都登记了演练」。
位置：`bash scripts/verify-gates.sh`（默认全跑；`--only <节号>` 只跑受影响演练）；CI 里由 `gates-canary` job 调用同一脚本，不另写一份注入逻辑。
_Avoid_: 给门禁自检加"整体跳过"开关（`--skip` / `BLOGX_SKIP_GATES` 之类一律拒绝；零项选中按失败处理）。

**假绿 / 门禁撒谎**：
门禁"看起来通过但实际没执行"的失效形态：测试缓存命中、静默跳过、子 shell 吞掉退出码、生成器静默跳过整份写入仍 exit 0。
位置：`docs/architecture/governance.md` §1.3；对策是跳过的步骤必须打印警告、CI 把跳过变成失败。
理由：用「生成后有没有差异」当契约判据时，生成器静默跳过时差异为空，检查会误判为"契约未过期"而全绿；所以契约未过期判定改成"重新生成到临时文件逐字比对 + 条目数量不下降 + 本次新增结构在场"。
_Avoid_: 用 `git diff --exit-code` 当契约判据（生成器静默跳过时差异为空，且工作区脏会假红，人习惯性忽略）。

**golden 测试**：
写死种子、逐字节比对、**不做归一化**的响应快照测试；只给 5 个只读模块做（comment / search / site / notification / analytics）。
位置：`internal/<模块>/adapter/http/testdata/`、`testkit/golden.go`；`UPDATE_GOLDEN=1` 重写。
_Avoid_: 把 ID / 时间抹成占位符再比（`123`→`"123"` 这类线上会炸的错就再也发现不了）。

**testkit（含有状态 fake）**：
测试基建包：可注入的 Clock / IDGen、fixture、golden、容器夹具，以及**带状态**的假仓储（能模拟冲突、回滚、事件失败，gomock 表达不了）。
位置：`backend/internal/testkit/`（golden / fixture / mysqlcontainer）、`internal/<模块>/apptest/`（有状态 fake）。
_Avoid_: gomock（只能验"调了哪个方法、传了什么参数"）、`test/testutil` 的全局覆盖写法（已删）。

**契约测试（真 MySQL / 不假 Safe）**：
adapter 层用 testcontainers 起真 MySQL 验 SQL 与 mapper；SQLite 不冒充 MySQL。
位置：`//go:build integration` + `internal/testkit/mysqlcontainer`；`BLOGX_SKIP_INTEGRATION=1` 跳过时必须打印警告。
_Avoid_: 用 SQLite 跑 MySQL 的 SQL（`ON CONFLICT`、锁、JSON 函数行为不同 = 假 Safe）。

**覆盖率门槛（分层阈值）**：
按层设阈值而不是一个总数：domain ≥90%、app ≥85%、platform/log ≥90%、adapter 每方法至少 1 条，整体不设；前端读者站 60/50/66/60，admin 只卡 `app/utils/**` 的 95/90/95/95。
位置：两端 `vitest.config.ts`、CI `frontend-test`；`passWithNoTests` 必须为 `false`。
_Avoid_: 追求整体覆盖率数字（只会养出垃圾测试）。

**不变量台账（Invariant Ledger）**：
记录全仓隐式不变量与验证结论的三态机器可读清单（`已证明` / `已证伪` / `不可判定`），按类别映射到 TLA+/TLC 模型检验、演绎证明加属性/模糊反例搜索、或 `archcheck`/编译期约束。
位置：`docs/verification/invariants.yaml`（[ADR-0040](./docs/adr/0040-formal-verification-and-dual-tier-property-testing.md) 已交付）。
_Avoid_: 把普通单测包装成「形式化证明」；省略模型前置假设与状态空间边界。

**历史缺陷台账（Bug Ledger）**：
基于 v2 全部 git 提交（含混带修复的 `feat`/`refactor`）、GitHub 已关闭缺陷 Issue/PR 与 `AGENTS.md` 线上事故去重汇总的回归清单（不含未关闭的 open Issue），每条区分「可属性化」与「不可属性化（附理由）」并绑定对应测试或门禁 canary。
位置：`docs/verification/bug-ledger.yaml`（[ADR-0040](./docs/adr/0040-formal-verification-and-dual-tier-property-testing.md) 已交付）。
_Avoid_: 仅按 `label:bug` 过滤 GitHub Issue（本仓该标签为 0）；给布局/水合/打包/运维类缺陷硬套「假属性测试」。

**双档验证（PR 有界 / Nightly 深度）**：
属性测试、Fuzz 与 TLA+/TLC 模型检验的两档执行口径：PR 门禁跑固定 seed 有界迭代、`testdata/fuzz` 语料回放与有界状态空间检验（增量目标 ≤ 30s、100% 可复现）；夜间定时任务跑高样本随机 seed、长时 fuzz 与扩界 TLA+（`docs/verification/tla/nightly/*.cfg`），命中反例后固化回语料库。
位置：`docs/verification/`、`scripts/gates/gates.json`（[ADR-0040](./docs/adr/0040-formal-verification-and-dual-tier-property-testing.md) 已交付）。
_Avoid_: 在 PR 门禁跑无界随机 seed 导致偶发红灯或拖慢 CI。

**减码双口径（全仓文本行 / 手写生产代码行）**：
评估代码库瘦身时并行汇报的两个净行数指标：主口径为全仓 git 追踪文本行（含测试与生成契约，排除 `.xdb` 等二进制文件），辅口径单列手写生产代码净行数（`backend` Go 非测试 + 双端非测试非生成 + `scripts/`）。
位置：`docs/verification/README.md`。
_Avoid_: 把二进制 `.xdb` 算进行数；靠压低覆盖率门槛或删除真实断言凑减码比例。

**有界异步日志管道**：
日志写入模型：`Emit` 只投递（O(1)）→ 双限额有界队列 → 单写协程批量写 ClickHouse → 失败落 WAL，恢复后重放。
位置：`backend/internal/platform/log/`（`emit.go`、`event.go`）；本地兜底目录 `logs/wal`。
_Avoid_: 在请求路径里 `json.Marshal`、写文件、调雪花 ID（v1 病灶）；`any` 或结构体进日志字段（archcheck R9 拦）。

**日志 Kind（可丢 / 不可丢）**：
日志分类决定"队列满或 ClickHouse 挂掉时能不能丢"：runtime / access 可丢（计数 + 采样告警）；audit / login / cdc / replay 不可丢，必须落 WAL。
位置：`internal/platform/log/event.go` 的 `Kind`；ClickHouse 每类一张表，各有 TTL。
易混：Kind 是日志**分类**，不是日志**级别**（`Level`）；`ai_call` 是后来追加的第 6 类（见"AI"一节）。

---

## 六、AI

**eino**：
CloudWeGo 的 LLM 组件框架（eino-ext 提供各供应商适配）；本项目所有供应商调用最终都由它的组件发出。
位置：`internal/platform/llm/factory.go` 按 vendor 分发到 `model/openai`、`model/claude` 等组件。

**platform/llm**：
唯一真正发 HTTP 的 AI 网关层：报文映射、重试（网络错 / 429 / 5xx）、错误码、channel 契约都在这里。
位置：`backend/internal/platform/llm/`（`spec.go`、`factory.go`、`chat.go`）。
_Avoid_: 在业务包里自己拼 `Authorization: Bearer` 加 SSE 扫描（v1 那套 332 行手写实现已删）。

**ai.Chat / ai.ChatStream**：
业务侧唯一出口：6 个 AI 子包只调这两个函数（带用量的版本是 `ChatDetailed` / `ChatStreamDetailed`），换框架或供应商不动业务代码。
位置：`backend/internal/ai/llm.go`。

**ProviderSpec**：
从模型路由结果投影出来的供应商强类型入参（vendor / model / api_key / base_url / region / max_tokens / temperature / effort …），是"配置字段 → 供应商字段"的翻译结果。
位置：`internal/platform/llm/spec.go`；路由解析与投影在 `internal/ai/routing.go`（`ResolveRoute` / `specFromProvider`）。

**供应商（vendor）**：
八个可选后端：openai / claude / gemini / ark / deepseek / qwen / qianfan / openrouter；每家要哪些字段、哪些是 secret，由元数据描述。
位置：`internal/ai/app/vendors.go`、`GET /ai/providers/vendors`。
易混：vendor 是"哪家协议"，model 是"哪个模型"；ark 的 model 填的是推理接入点 ID（`ep-xxx`），不是模型名。

**模型配置池（Provider / `ai_provider_models`）**：
可并存的多条底层模型配置实例集合，存放在既有 `ai_provider_models` 表（`name` / `vendor` / `model` / `enabled` 列化，各家差异字段进 `config` JSON，零 DDL）。被任意模型档位（主或备）引用的实例不允许删除（返回 `ai.provider_in_use`）；`enabled=1` 保留作 `default` 档位未显式绑定时的兼容兜底。
位置：表 `ai_provider_models`、`internal/ai/adapter/mysql/provider.go`、`internal/ai/app/provider.go`、`conf.AI.Providers`；决定见 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
易混：它是底层的"模型配置实例"，不是按业务能力抽象的「模型档位（Profile）」，也不是「供应商（vendor）」协议名。
_Avoid_: 说全站同一时刻只能启用一条模型配置（旧单模型口径，已升级为多实例池）；把「模型配置池」叫成「模型档位」或直接叫「vendor」。

**模型档位（Profile）**：
位于场景与模型配置池之间的逻辑能力层，存储在运行时配置 `ai.profiles`（零 DDL）。内置不可删除的 `default`（默认主力）档位，管理员可按需新增 `fast`（轻量高速）、`strong`（深度推理）等自定义档位；每个档位绑定主 `provider_id`、可选备用 `fallback_provider_id`、温度 `temperature` 与思考深度 `effort`。
位置：`backend/conf/conf_ai.go`（`AIProfile`）、`backend/internal/ai/routing.go`、`backend/internal/site/app/ai_routing.go`、后台「站点配置 → AI 助手 → 模型与路由」（`/site/ai/models`）；决定见 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
易混：它不是 `frontend/env/` 里的前端 env profile，也不是具体一条 `ai_provider_models` 行。
_Avoid_: 把模型档位叫成「模型配置」或「渠道」；在业务代码里硬编码 `provider_id` 跳过档位层。

**场景路由（Scene Route）**：
「业务场景 → 模型档位」的映射表，存储在运行时配置 `ai.scene_routes`（零 DDL）。每个业务场景（见 `CallMeta` 的 10 个场景常量）声明自己绑定的档位；未配置或指向不存在档位时自动回落 `default`（`agent_router` 优先复用有效 `fast` 档位，再回落 `default`）。
位置：`backend/conf/conf_ai.go`（`AI.SceneRoutes`）、`backend/internal/ai/routing.go`（`ResolveRoute`）、后台「模型与路由」子页；决定见 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
_Avoid_: 把场景直接绑死在某个 `provider_id` 上（换模型要改多处）；把场景路由和 HTTP 路由混为一谈。

**运行态续传 / RunHub（Agent Run Resume / RunHub）**：
全站智能体的单次异步生成与断线续播机制：生成任务经 `safego.Go` 脱离 HTTP 生命周期运行（120s 硬超时），流式 `delta` 经微批合并写入带 5 分钟 TTL 的 Redis Stream（`blogx:ai:run:<id>:events`）与元数据 Hash（`blogx:ai:run:<id>:meta`），并由进程内内存扇出中心 **`RunHub`** 实时推给在线 SSE 订阅者；刷新或断线重连仅用非阻塞 `XRANGE` 按游标补齐遗漏事件后再挂入 `RunHub`，全程零占用 Redis 阻塞连接。
位置：`backend/internal/ai/agent/{manager.go,hub.go,types.go}`、`backend/internal/platform/redis/redis_ai_run/store.go`、`POST /api/ai/agent/runs`、`GET /api/ai/agent/runs/:id/stream`、`POST /api/ai/agent/runs/:id/cancel`；决定见 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
易混：它只负责**单次进行中任务的 5 分钟短期续传**，不是服务端聊天记录存储（历史对话只存在用户浏览器 `localStorage`）。
_Avoid_: 把 Redis 运行态叫成「服务端聊天记录」或「会话持久化」；在 SSE 订阅路径使用 `XREAD BLOCK` 占住 Redis 连接；把「关闭面板」等同于「取消运行态」。

**前端动作（Client Action）**：
智能体经 SSE `ui_action` 事件下发、由读者站 `useJellyActions` 受控执行的站内语义交互白名单，严格分两档安全边界：第 2 档无副作用动作（`navigate_page` / `scroll_to_heading` / `set_theme` / `open_modal`）前后端双重校验白名单后幂等自动执行；第 3 档有副作用写操作（`like_article` / `bookmark_article` / `follow_author` / `create_draft_with_outline`）前后端双重强制 `confirm: true`，只渲染操作确认卡片，由用户点击确认后才调用真实业务接口。每条动作凭唯一 `action_id` 落盘防重，刷新补流不重复执行。当语义白名单无法覆盖页内筛选、翻页或安全搜索预填时，可在授权范围内回落到有界、快照验真的 **DOM 页面操控兜底工具**（`dom_observe` / `dom_scroll` / `dom_input` / `dom_click`，经 SSE `dom_tool_call` + `POST /api/ai/agent/runs/:id/tool-result` 往返，受 `ai.agent.dom_agent_scope`、禁区路由物理隔离、陈旧 `snapshot_id` 拒绝与写操作确认卡片约束）。
位置：`backend/internal/ai/agent/{client_actions.go,dom_policy.go,dom_tools.go}`、`frontend/app/composables/{useJellyActions.ts,useJellyPanel.ts}`、`frontend/app/utils/{jellyDomGuard.ts,jellyDomController.ts}`、`frontend/app/components/jelly/JellyAiPanel.vue`；决定见 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
易混：它与服务端第 1 档「只读数据工具（Toolkit）」不同——数据工具在后端 Graph 查库/查 ES，前端动作与 DOM 操控经 SSE 下发到浏览器执行；两者优先级为「语义白名单优先、受控 DOM 原子工具兜底」。
_Avoid_: 把它做成无护栏的「自由 Computer Use / 任意 DOM 点击」；允许模型不经确认卡片静默触发写接口或复用陈旧 `snapshot_id`；把外链或 `/admin`、`/studio/settings` 等禁区路由放进 `navigate_page` 或 DOM 操控。

**两层开关**：
AI 真正可调用要同时满足站点总闸 `ai.enable`（runtime_config 的 `ai` 段，位于「站点配置 → AI 助手 → 基础与外观」）与目标场景路由能解析出有效模型配置（`default` 档位绑定或兼容兜底 `enabled=1`）；读者站右下角浮窗显隐由独立的 `ai.assistant_enabled` 控制，关掉浮窗不影响后端评分与合规能力。
位置：`docs/architecture/ai-integration.md` §五、`backend/internal/ai/routing.go`、`frontend_admin/app/components/settings/SettingsAi.vue`。
易混：关总闸（`ai.enable`）、关浮窗（`ai.assistant_enabled`）与缺少可用模型配置是三件事，报错文案与影响范围各自独立。

**Active（conf.AI.Active）**：
派生的"当前启用的模型配置"字段，`yaml:"-" json:"-"`，由装配层从 ProviderService 的内存快照填入（同时填充 `conf.AI.Providers` 全量池快照），供未显式绑定 `default.provider_id` 时平滑兼容兜底。
位置：`backend/conf/conf_ai.go`；读取点是 `internal/ai/routing.go` 的 `ResolveRoute`。

**CallMeta（scene）**：
挂在 ctx 上的调用元数据（scene / user_id / request_id / trace_id / is_admin / billing / prompt_version），给 token 用量日志与每日额度用；固定 10 个场景：`scoring / metainfo / overwrite / diagnose / search_rewrite / search_answer / moderation / agent_chat / article_companion / agent_router`。
位置：`internal/ai/callmeta.go`；`WithCallMeta`、`callCtx(c)`。

**KindAICall / ai_call_logs**：
AI 调用日志（场景、模型、token、cached_tokens、耗时、失败原因），第 6 类平台日志；TTL 400 天、`ORDER BY` 以 ts 打头，**不记 prompt 与回复正文**。
位置：`internal/platform/log/event.go`、ClickHouse 表 `ai_call_logs`、`GET /logs/ai`、`GET /data/ai-usage`。

**AI 每日额度（ai daily quota）**：
八项 AI 场景各自的「每人每自然日」调用上限，配置在 `ai.daily_limits`（含 `agent_chat`，`0` 表示不限；负数与超过 9999 保存时被拒绝）。
计量单位默认是**一次出站模型调用**（`ai.Chat` / `ChatStream` 出口是默认收费点），两类多步场景按**动作级预扣（`BillingPrecharged`）**计量：一次评分动作（`scoring`）只算一次（长文分块不重复扣）；一次智能体提问（`agent_chat` 与 `article_companion` 共用 `agent_chat` 桶，`agent_router` 随同次预扣）在 `RunManager.CreateRun` 入口只扣一次。
三条跳过规则：管理员、没有用户归属（`user_id=0` 的异步链路）、已预扣或只记日志的调用（`CallMeta.Billing`）。
额度用尽返回 `ai.daily_limit_exceeded`，额度服务故障返回 `ai.quota_unavailable`（失败关闭、不放行）。
位置：`backend/internal/ai/quota.go`、`backend/internal/ai/callmeta.go`、`backend/internal/ai/agent/manager.go`、`backend/internal/platform/redis/redis_ai_quota`、`backend/config/site_default_settings.yaml`；决定见 [ADR-0028](./docs/adr/0028-ai-daily-quota.md)。
_Avoid_: 用「每日配额」指那个**单一站点级数字**（该字段 `daily_quota` 已删除）；说智能体每调用一次工具就再扣一次日额度（动作级预扣一次提问只扣 1 次）；说"评分每天能评 20 次模型调用"（单位是评分动作）。

**额度延迟重审（quota-deferred review）**：
作者当日合规判定额度用尽时的收尾：文章从「已发布 + 待可见」改回**「审核中」但不建待处理任务**，同一条合规事件推迟到次日零点后（带抖动）重投，作者收到系统通知；每日兜底扫描把「审核中 + 无待处理任务 + 超过 24 小时」的文章转人工，防止投递丢失导致永久悬挂。
位置：`backend/internal/article/app/{publish_judge.go,compliance_transition.go,compliance_sweep.go}`、`backend/app/{publish_judge.go,cron_wiring.go}`、`internal/platform/cdc/outboxrelay/reschedule.go`；决定见 [ADR-0028](./docs/adr/0028-ai-daily-quota.md)。
易混：它与「转人工」不是同一落点——转人工会建一条待处理任务，延迟重审当天**不建**；只有兜底扫描（事件丢了）才把它转人工补上任务。
_Avoid_: 叫它「审核失败」或「合规拒绝」；说"额度用完作者就发不出文章"（作者不会被拒稿，只是当天不可见、次日重审）。

---

## 七、环境与部署

**role（-role）**：
进程角色开关：`api` / `river` / `image-ref` / `cron` / `worker` / `all`；CDC 消费者只在 worker 类角色里起。
位置：`./server -role=all`（生产单机）；`README.md` §八。
易混：只起 `-role=api` 就没有 CDC 消费者——新文章永远进不了 ES，而且不报错。

**entrypoint 自举**：
容器首次启动的自动初始化：以"`runtime_config_models` 表是否存在"判断是否已经初始化过，缺表才跑 `-db` 与 `-es -s ensure`。
位置：`deploy/docker/api/entrypoint.sh`。
易混：新增的表**不会**被自动创建（只要那张判断表已在），要手动 `-db`。

**存活（liveness）/ 就绪（readiness）**：
两个语义严格分工的端点：`/health` 只看进程能否处理请求（容器 healthcheck 用它）；`/health/ready` 有 `failed` 组件就返回 503（部署验收用它）。
位置：`/health`、`/health/ready`（刻意只在内网可达）；compose healthcheck 必须留在 `/health`。
_Avoid_: 把 compose healthcheck 改成 `/health/ready`（CDC 一挂会连带 nginx 起不来、全站不可用）。

**health.Registry（组件状态注册表）**：
进程内并发安全的组件状态表：`starting` / `running` / `stopped` / `failed` / `disabled`；只有 `failed` 会让就绪检查变红。
位置：`backend/internal/platform/health/registry.go`；`WireWorker` 里每个失败出口都要登记。
易混：`disabled` 必须记，否则"CDC 没启用"和"CDC 挂了"在观测上完全无法区分。

**verify-deploy.sh（部署验收）**：
部署的最后一步：必须 `healthy:true` **且** `cdc_river` 状态是 `running`，否则不算部署成功。
位置：`scripts/verify-deploy.sh`；`BLOGX_REQUIRE_CDC=0` 供纯 api 部署关掉第一项检查。
易混：只看 `healthy` 不够——`disabled` 也是 healthy。

**compose 服务名 / 容器名**：
compose 服务名用下划线（`blogx_server` / `blogx_web` / `blogx_admin`），容器名用连字符（`blogx-server` / `blogx-admin`）；命令里用错会报 `no such service` 或 `No such container`。
位置：`deploy/compose/production/docker-compose.yml`。

**BLOGX_NGINX_ENV（nginx 四形态）**：
一个变量决定 nginx 形态：`local`（只监听 80）/ `test` / `production` / `api-only`，由 `render-config.sh` 推导域名、证书、upstream 与子站开关。
位置：`deploy/docker/nginx/nginx.conf.tmpl`、`deploy/docker/nginx/render-config.sh`。

**profile（前端 env profile）**：
前端读 `env/<profile>.env` 并叠加 `env/common.env`，profile 由 `pnpm dev` / `pnpm build` 脚本注入：`local-local` / `local-test` / `test` / `production`。
位置：`frontend/env/`、`frontend_admin/env/`；容器部署时运行期映射成 `NUXT_*`，所以换环境不用重建镜像。
_Avoid_: 让前端读 `.env`（不读；且每份 env 只能写本应用前缀的键，白名单外直接忽略）。

**BLOGX_APP_ENV**：
环境标识 `dev` / `test` / `production`；代码只把 `production` 当作生产，它给 refresh Cookie 加 `Secure`。
位置：`deploy/compose/production/.env`。
易混：历史写法 `prod` 仍被兼容（启动日志会提示迁移），但新配置一律写 `production`；http 环境必须是 `dev`，否则表现是"能登录、刷新后掉登录"。

---

## 八、前端呈现与品牌

**Jelly（捏捏）**：
读者站右下角常驻的果冻方块软体角色，同时是读者站 **AI 的唯一对话入口**：挂载在根壳层 `frontend/app/app.vue`（覆盖含 `/studio/**` 在内的全部读者站页面，跳页不销毁面板；管理后台没有它）。点它打开从角色生长出来的非遮罩软面板，接入全站智能体运行态三接口（支持阅读页上下文伴读、多标签页实时同步、5 分钟断点续传与白名单前端动作）；关闭或收起面板不中断后台生成，仅显式点击「停止生成」触发取消。位置**纯 CSS 固定右下角、不可拖拽**（`position: fixed` + `right`/`bottom` 吃安全区，不持久化坐标），也能**收进窗口右边缘**：收起后只留贴右边缘**垂直中部**的薄玻璃把手（可见 16px、命中区 ≥44×44、`z-index: 50`），收起状态存 `jelly:drawer-collapsed`（脏值 / 读不到存储时一律按展开）。
位置：根壳层 `frontend/app/app.vue`、组件 `frontend/app/components/jelly/{JellyLauncher,JellyAiPanel}.vue`、状态与同步 `frontend/app/composables/{useJellyAssistant,useJellyPanel,useJellyReaderContext,useJellyActions}.ts` 与 `frontend/app/utils/jellyChatSync.ts`（六态 `idle` / `hover` / `press` / `open` / `collapsed` / `disabled`）。取舍见 [ADR-0010](./docs/adr/0010-jelly-replaces-traditional-ai-entry.md) 与 [ADR-0038](./docs/adr/0038-ai-agent-multi-model-routing-and-resumable-runs.md)。
_Avoid_: 叫它"AI 对话框""聊天机器人"（它是入口角色，不是对话组件）；旧入口"首页右栏 AI 卡片 + 居中模态框"也不指代它；说「创作区 `/studio/**` 隐藏捏捏」或「关面板就中断生成」（均已升级）。

**JellyBin（果冻盒）**：
读者站与后台的**用户可见品牌名**（英文 JellyBin、中文副标「果冻盒」）；旧展示名 `BlogX` 不再使用。
位置：两端各一份品牌模块（读者站 `frontend/app/`、后台 `frontend_admin/app/`），集中导出英文名、中文名、字标结构、助手显示名、站点一句话介绍与版权行；改造前这些品牌串仍是散落硬编码。
_Avoid_: 把内部标识当展示名——仓库名 `blogx`、Go module `myblogx`、`BLOGX_*` 环境变量前缀、compose 服务名 `blogx_web` / `blogx_admin` / `blogx_server`、`blogx-theme` cookie 与 `blogx_access_token` / `blogx_profile_snapshot` 存储键都不改名。

**后台三级菜单（three-level / multi-level admin nav）**：
后台侧栏支持「分组 → 分组 → 页面」多级树（含「文章审核设置」四级）；分组 key 是**层级链**（`group:站点配置 / AI 助手`），不是标签名，否则两层同名前缀会共用一份展开态。
主要分组包括「站点配置」下的「站点 / 用户操作 / 验证码与通知 / 内容修改与发布 / 站点界面 / AI 助手」（[ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)）；其中「AI 助手」下辖 4 个单组件互斥切片子页（基础与外观 `/site/ai`、模型与路由 `/site/ai/models`、智能体与工具 `/site/ai/agent`、额度与策略 `/site/ai/quotas`）；不进菜单的旧地址跳转页登记在 `ADMIN_REDIRECTS`。
位置：`frontend_admin/app/utils/menu.ts`（树、拍平、`navGroupKey`、对账）、`components/admin/AdminNavTree.vue`、`assets/css/admin.css` 的 `data-depth='2'`。
_Avoid_: 用标签名当分组 key；把 `/media` 当成菜单项（它是跳转页）；说"菜单项级权限门控"（`AdminNavNode` 没有权限字段，不做按项门控）。

**光标挂件（cursor charm）**：
读者站的**纯装饰**角色：站标用一条「挂绳」系在指针上，随指针被拖行、摆动。它不响应点击、不抢焦点、不承载任何功能——读者站唯一的功能性入口仍是「捏捏」。
位置：读者站 `frontend/app/components/deco/CursorCharm.vue`（挂件组件）与 `frontend/app/composables/useCursorCharm.ts`（驱动它的 composable）；素材复用 `utils/brand.ts` 的 `logo` 资产（与 `favicon.ico` 同一张画）。
_Avoid_: 叫它「鼠标挂件」（触控板用户没有鼠标，本仓库一律说「指针」）；用「鼠标追随特效」「cursor effect」指代它（通用词，也指 `usePointerSpecular` 那类非挂件效果）。

**挂绳（tether）**：
光标挂件里连接指针与站标的那条绳：**指针端 = 指针热点 + 指针端偏移**（`deco.charm.pointer_offset_x` / `pointer_offset_y`，默认右下 3px，每轴 -24–24，可在后台调整；`0` 是合法值，等于指针端正好压在热点上），站标端自由，形状与摆动由物理模拟逐帧求出，不是一条静态描边。
位置：同「光标挂件」。这个偏移只在**指针端节点**一处换算，渲染层不得再单独偏一次 —— 否则弧垂与张力都算在错的原点上，快速拉扯时起点会与绳子脱节。
_Avoid_: 把它当成挂件的描边或阴影；用「绳子」「线」当正式名；说"指针端固定在光标上"（固定的是"热点 + 偏移"这个点）；把「指针端」叫「绳头」（旧叫法，已退役）。

**语义色 token**：
呈现层颜色的唯一消费口径，分两层：**原始层**锁死五个色相（奶油白 `#FDFBF6`、暖灰 `#F2EEE6`、包豪斯黄 `#F5C518`、珊瑚橙 `#FF6B4A`、功能蓝 `#0066CC`/`#2997FF`，各带品牌前缀，不新增第六个）→ **语义层**（底色、纸面、墨色、结构线、高亮底、危险、链接、焦点环、阴影、玻璃、圆角等），组件只消费语义层。暗色是同一组语义 token 的第二份取值，由站点根类承载，不是另一套色板；带透明度的取值一律由 `rgb(var(--*-rgb) / α)` 三元组派生。
位置：`frontend/app/assets/css/tokens.css` 与 `frontend_admin/app/assets/css/tokens.css`（两端**逐字节同源**，由同步门禁保证）；两端 Tailwind 配置承载色板类名，Naive `themeOverrides` 从 token 取值。漂移门禁扫描组件与样式里的裸色字面量（含 `.ts` 里的 CSS 字符串）。
_Avoid_: 在组件或样式里写裸十六进制 / `rgba()`（token 文件、品牌资产、OG 生成物除外）；写死 `rgba(r,g,b,α)` 常量而不走 `--*-rgb` 三元组；只改一端 token 而不走同步门禁。
易混：旧口径"克莱因蓝作主色、结构线一律 1px 蓝"已退役（见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md)），不要再用它描述主色。

**中性石墨阶（graphite scale）**：
语义层里墨色与结构线所用的无彩灰阶，由暖灰去彩派生，因此**不算新增色相**；亮色是暖石墨，暗色是同一条明度阶梯上的中性暗阶（刻意不取暖黑，暖黑压上白玻璃会发浊）。
位置：`tokens.css` 语义层的 `--color-ink` / `--color-ink-muted` / `--color-ink-faint` 与 `--color-line` 三档。
_Avoid_: 把它当成第六个色相（它是暖灰的派生层级）；继续用"黑 = 深蓝"的旧取值。

**功能蓝（interactive blue）**：
只承担"这里可以点"的交互指向——文字链接与焦点环；不做铺底、不做 CTA 填充、不做墨色。亮色 `#0066CC`（对白 4.5:1）、暗色 `#2997FF`（苹果只在暗色用它，对白底仅 2.7:1，不能作亮色链接文字）。
位置：语义层 `--color-link` / `--color-focus`，取值见 `tokens.css` 原始层。
_Avoid_: 把它当品牌色或主色；把 `#2997FF` 用在亮色下的文字上。

**液态玻璃层（glass layer）**：
只允许出现在**导航/控制层**的半透明材质（顶栏、浮层、抽屉、捏捏面板、胶囊、悬浮控件），两档 `--glass-thin` / `--glass-thick`；正文、卡片、列表等内容面一律不透明实体面。
位置：`tokens.css` 的玻璃组 token；取舍与降级规则见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md) 与改造方案第 3 批。
**唯一的内容面例外**是「合集/项目文件夹卡」的前盖 flap —— 只有 flap 一层，背板与封面卡仍是不透明面，且必须带 `@supports not (backdrop-filter)` 与 `prefers-reduced-transparency` 降级；登记见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md)。
_Avoid_: 在内容面/正文上叠玻璃（文件夹卡的 flap 是登记过的例外，别处一律不适用）；把玻璃当成"装饰性半透明"到处铺（`backdrop-filter` 会让元素成为 backdrop root，嵌套玻璃只会读成平灰）。
易混：玻璃层 ≠ 半透明卡片——前者是控制层材质，后者是非法用法。

**圆角阶梯（radius scale）**：
五个圆角档位 `--radius-sm/md/lg/xl/pill` 的统一口径（控件 8–14、卡片 20、浮层 28、胶囊 pill），取代旧的"圆角归零"；嵌套层的子圆角 = 父圆角 − 内边距。
位置：`tokens.css` 的圆角组；Naive `themeOverrides` 的 `borderRadius` 从它取值。
_Avoid_: 在组件里写 `rounded-[18px]` 一类裸圆角字面量。

**首屏封面（editorial hero）**：
首页顶部的**满幅图形封面**，是全站唯一的"编辑部式例外区"：横向色带、超大 h1、指针尾迹（默认像素尾迹，可切回墨流）、标题下发丝基线、下沿刻度、方括号/箭头记号、胶囊小签，视觉素材取自运营上传的首张轮播封面。它没有卡片边框与纸面底色，轮播控件并入其中；记号与下沿刻度构成右下角整组。
位置：`frontend/app/pages/index.vue` 首屏区块与 `frontend/app/components/article/BannerCarousel.vue`；取舍见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md)。
_Avoid_: 叫它"首屏卡片 / hero 卡片"（卡片形态已废）；把它当成可复用的版式模板（只允许出现在首页首屏）；用「线条场」指代已删除的那 15 条横条（它是历史实现，不是版式元素）。

**首屏指针尾迹（home pointer trail）**：
首屏深墨背景板上跟随指针的纯装饰图层，有两个样式：**像素尾迹**（默认）与**指针墨流**（`deco.home_trail = smoke`）。两者共用同一个图层位，都不吃点击、不进 Tab 序列；`prefers-reduced-motion` 下都不启动。取舍见 [ADR-0031](./docs/adr/0031-home-trail-pixel-smoke-switch.md)。
_Avoid_: 把"尾迹"当成一个具体实现（它现在是可切换的样式；别再说"首屏只可能是墨流"）。

**像素尾迹（pixel trail）**：
首屏默认的指针尾迹样式：指针划过时按网格坐标「盖章」出一串方块，方块带轻微随机抖动、按寿命淡出，颜色取自 token `--jelly-yellow`（与首屏黄色色带同一支）。实现是自写的 canvas（`frontend/app/composables/usePixelTrail.ts`），不引第三方包：尾巴是一串弹簧结点（头结点弹向指针、后面每节弹向前一节），弹簧参数取 `SPRING_TRAIL` / `SPRING_TRAIL_TAIL`，所以有惯性而不是一阶 lerp 的「延迟感」；观感参照 [reactbits.dev/animations/pixel-trail](https://reactbits.dev/animations/pixel-trail)。
_Avoid_: 叫它"粒子 / 鼠标拖尾"（它是一层会淡出的网格方块，不是粒子系统）；在组件里写色值（颜色只能来自 token）。

**指针墨流（ink fluid）**：
首屏的**备选**尾迹样式（`deco.home_trail = smoke`）：深墨背景板上跟随指针的 GPU 流体墨迹，指针划过时把速度与染料一起推开，墨在底上晕开、慢慢褪回淡白。默认只在指针移动时启动；指针停 2.5s 后停掉 RAF，最后一帧留在画布上。只用两档中性反白 token，不引入新色相；无 WebGL2 或用户要求减少动态时退化为纯深墨底 / 固定静帧。
位置：`frontend/app/components/home/HomeInkFluid.vue` + `frontend/app/composables/useInkFluid.ts` + `frontend/app/utils/inkFluid.ts`；算法参考 `WheatXie/uiarc-pro-reverse` 的 `ink-fluid`，落到 Vue/Nuxt 后由 RAF 驱动。
_Avoid_: 叫它"粒子 / 鼠标拖尾"（它是稳定流体模拟，不是一串粒子）；把它当成可复用到列表页的装饰（只允许首屏）；在 `prefers-reduced-motion` 下继续跑动画。

**轮播封面（banner cover）**：
首屏轮播面板里的那张图，是运营在**上传前就按 16:9 定形好**的成品文件；面板比例固定、不随屏宽变化，因此同一张图在任何屏幕上是同一个形状，读者端固定居中渲染、不读任何构图参数。
位置：后台「媒体运营」的轮播图列表（选图 → 定形预览 → 上传）与读者站首屏面板；上传后契约里只有封面 URL，没有焦点 / 缩放字段。
易混：轮播封面 ≠「首屏封面」——后者指整个编辑部式版式区块，轮播封面只是它里面的视觉素材。
_Avoid_: 叫它"横幅图 / banner 海报"（它是首屏面板里的封面图，不是通用横幅）；再说"重新取景 / 调焦点 / 改缩放"（取景体系已退场，改构图只能重选原图重新定形）。

**头像定形（avatar squaring）**：
个人头像在**上传到服务器之前**于客户端完成的文件级改动：把任意比例的图片**裁成 1:1 并降采样到固定边长（256）**，产出的是一张新 PNG，原图不上传、不入库。它改动的是**图片文件本身**；封面定形同理——轮播 / 文章 / 合集 / 项目封面也在上传前按 16:9 裁切并降采样（见 [ADR-0013](./docs/adr/0013-banner-framing-as-parameters.md)），两者是并列且互不包含的两个概念，都不再有"参数 + 渲染层复现"的中间态。**裁剪区域怎么来**：与目标比例相差 ≤1% 时自动居中裁；不合规时弹出**裁剪窗**由作者自己选区域（拖动 + 1–3× 缩放，确认后把结果烤进新文件，取消即中止本次上传），两条路径的产物都是新文件，任何裁剪参数都不入库。
位置：`frontend/app/components/studio/SettingsProfileSection.vue` 的头像上传入口与其客户端处理工具；封面对应在创作页 / 后台媒体运营 / 合集 / 项目的封面上传处；裁剪窗与定形工具由两端逐字节同源的 `imageShaping` 家族提供。取舍见 [ADR-0013](./docs/adr/0013-banner-framing-as-parameters.md)（封面上传前定形）。
_Avoid_: 叫它「取景」「crop」（取景体系已删除）；说成"改已有头像文件"（每次上传产生的是新文件）；把它当成服务端或存储侧裁切——裁剪窗只在浏览器里、上传前出现。

**品牌资产例外（brand asset exception）**：
`brand/logo-256.png`、`brand/jelly-flat.svg`、`apple-touch-icon.png`、`og-image.png` 允许自带品牌色，不受"只消费语义色 token"与漂移门禁约束（同 App 图标惯例）；但品牌资产**不随主题切换变体**。
位置：`frontend/app/utils/brand.ts` 的 `BRAND_ASSETS`（`logoWhite` 按 ADR-0011 批次 0 删除）。
_Avoid_: 再造一张"暗色专用 Logo"——`logo-512-white.png` 是无 alpha 通道的白底方块，正是不透明白边的来源。

**动效档位（motion tier）**：
动效预算的分级名字，现行是**档位 C**：三档时长 120 / 200 / 320ms + 单一缓动 + stagger 40ms，允许**装饰与版面骨架**的区块级滚动进场（首屏色带、文章页头部、工作台外壳；位移 ≤12px）、视差 ≤10px、导航随滚动转玻璃；**正文区块与正文段落一律常显**（首页列表 / 置顶 / 右栏不做 `opacity: 0` 初态，否则进入站点时等于内容被隐藏），且强制尊重 `prefers-reduced-motion`。
位置：`tokens.css` 动效层与 `frontend/app/utils/motion.ts`（同一份预算，两处必须同改）。
档位 C 在 **JS 侧另有第二套预算**：`utils/motion.ts` 的「弹簧预设」，目前有三处消费者（标题大纲飞行器、消息中心接缝位移、首屏像素尾迹），是登记过的例外；CSS 侧的三档界面时长 + 单一缓动照旧。**三档之外另有登记的表达型时长**（`MOTION_EXPRESSIVE_MS`：`countUp` / `dragSettle` / `chartReveal` / `bannerCrossfade`），组件不得内联毫秒。登记见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md)。布局属性动画同样只有两处登记例外：消息中心接缝的 `margin-left` 与折叠/展开类容器的 `grid-template-rows: 0fr ↔ 1fr`（评论子楼、`AppHeader` 手机面板、`GroupedReaderList` 折叠面板；只在展开/收起那一刻改轨道，不逐帧）。`clip-path`（碎玻璃标题的碎片裁切 / 入场遮罩）是"只动 transform/opacity"的登记例外：不触发布局，逐帧只改合成 / 遮罩。
_Avoid_: 用"档位 B"描述现状；在 `prefers-reduced-motion` 下仍保留进场（弹簧在该偏好下必须落位为静止，不是放慢）；在组件里内联弹簧数字。

**合集/项目文件夹卡（folder card）**：
读者侧合集列表与项目列表的卡片形态：一张文件夹（背板 + 前盖 flap）里插着**一张** 16:9 封面卡，hover / 键盘聚焦时卡片上抽、flap 前倾，点击直接进详情。里面的封面就是该合集/项目已有的单张 `cover`（空封面时后端已回退到首篇公开文章封面）。
位置：两页共用的文件夹卡组件（新建），消费方 `frontend/app/pages/collections/index.vue` 与 `frontend/app/pages/projects/index.vue`；形态与交互口径见读者站视觉系统 ADR。
_Avoid_: 叫它"3D 卡片"（它是文件夹，不是可翻转卡片）；说"里面放三张封面"（只放一张，三张扇形方案已被否）；把「文件夹卡」与后台的树编辑器节点混为一谈。

**接缝（seam）**：
消息中心 tab 条的一体化分段控制里，激活块与相邻块之间被拉开的那道**间隙**。张开量由弹簧驱动，`margin-left` 是该条唯一允许布局动画的地方（全站的布局动画例外只此两处：本条与折叠面板的 `grid-template-rows`，见 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md) 约束 9）；激活块两侧（敞口侧）给圆角，闭合接缝侧为 0，免得贴着时啃出缺口。
位置：`frontend/app/components/inbox/InboxSubNav.vue` + `frontend/app/utils/subnavNeck.ts`（`seam*` 几何）；弹簧预设见 `frontend/app/utils/motion.ts` 的 `SPRING_NECK`。
_Avoid_: 叫「颈部」——参考组件里那条「凹曲连接面 + 渐变」的颈部已在 2026-11-07 返工时被明确**去掉**：激活块现在是独立的圆角块，接缝里不画任何连接形状。也不要用它指代激活块本身。

**弹簧预设（spring preset）**：
`utils/motion.ts` 里集中定义的 stiffness / damping / mass 参数组，是弹簧动效的唯一来源；组件只能引用预设，不得内联数字。它与「动效档位」并列，是后者在 JS 侧的第二套预算，不是替代。
位置：`frontend/app/utils/motion.ts` 的 `SPRING_*`；由两条设计测试锁定（reduce 下必须落位、组件不得出现裸 stiffness/damping）。
_Avoid_: 在组件里写 `{ type: "spring", stiffness: 200 }`；把弹簧当成"档位 C 的替代"。

> 说明：本节新增词条（中性石墨阶、功能蓝、液态玻璃层、圆角阶梯、品牌资产例外、动效档位）出自 [ADR-0011](./docs/adr/0011-neutral-glass-visual-system.md)。该 ADR 已**交付**，上述词条描述的都是当前生效的实现口径；「语义色 token」词条中两端逐字节同源的约定已由 `scripts/check-token-parity.mjs` 保证，两份 `tokens.css` 现逐字节一致。
> 「轮播封面 / 头像定形」两个词条源自封面与头像的上传前定形：封面口径见 [ADR-0013](./docs/adr/0013-banner-framing-as-parameters.md)（已交付）；词条只定义概念，取舍（为什么改成上传前定形、为什么不存参数、历史封面为什么不迁移）见该 ADR。旧的「取景 / 焦点 / 缩放」三条词条已随取景体系退场删除；`crop` 契约字段、`banner.crop_invalid` 错误码与通用取景表在代码、契约与建表脚本中均不存在。

---

## 九、文章发布与运营位

**热门置顶（运营位）**：
首页首屏之后由管理员挑选并手动排序的文章位，最多 12 条；这 12 条按表里的行算，**失效行也占名额**（要在后台「热门置顶」页清理后才腾出来）。唯一真相是 `article_hot_top_models`（`article_id` 唯一 + `sort_order` + 软删），**不进 ES**；文章后来不再公开时置顶行保留、首页不展示，后台标「已失效」并可一键清理。公开读受「显示非管理员发布文章」开关约束：开关关闭时作者不是管理员的卡片不出现（与首页列表、搜索、详情同一口径）。
位置：表 `article_hot_top_models`；接口 `GET /articles/hot-top`（公开读卡片）、`GET /articles/hot-top/admin`（管理端全量，含失效行）、`POST|DELETE /articles/{id}/admin/hot-top`、`PATCH /articles/hot-top/order`；后台「热门置顶」页与文章管理列表的切换按钮（两者都读 admin 那份全量列表）；读者站 `frontend/app/components/home/HomePinnedSection.vue`。取舍见 [ADR-0015](./docs/adr/0015-publish-display-switches-and-hot-top-operator-slot.md) 决策 4–5。
_Avoid_: 「管理员置顶」（ES 旧派生字段 `admin_top` 的叫法，已删除）；「精选文章」（旧文案）；拿「热门置顶」指作者置顶。

**合集（collection）**：
由**管理员**维护的、有标题 / 描述 / 封面 / 展示开关与顺序的文章集合（"Nuxt 部署实战"这类专题）。与「热门置顶」是两套数据：合集没有条数上限，且主体是"一个有名字的集合"而不是首页排序位；作者不参与创建，读者只读。唯一真相是主表 `collection_models`；**收录关系与层次由「合集目录树」承载**（见本节「合集目录树」词条，[ADR-0019](./docs/adr/0019-named-outline-trees-as-the-only-shape.md)），旧的扁平中间表 `collection_article_models` 已下线（#225：代码不再登记，生产库由部署时手工 DROP）。失效口径沿用原来那套：文章后来不再公开时树节点**保留**，读者侧靠 JOIN 过滤、后台标「已失效」并可清理。合集**不进 ES**（运营编排不是可检索内容）。读者侧列表只出「展示中」的合集，篇数只算仍公开的文章；未展示的合集对读者按**不存在**处理（不返回"这个合集未发布"），管理员仍可打开。封面为空时读模型回退到首篇公开文章的封面（即树中深度优先的第一个文章节点）。
位置：表 `collection_models` + `collection_outline_node_models`（DDL 见 `backend/internal/platform/mysql/ddl/schema.sql`）；接口 `GET /collections`、`GET /collections/{id}`（公开读，detail 回嵌套树）、`GET|PUT /collections/{id}/outline-tree`、`GET /collections/admin`、`POST /collections`、`PATCH /collections/{id}/display`；后端 `internal/article/domain/collection`（规则与读模型）、`app/collection.go`、`adapter/mysql/collection_repo.go`、`adapter/http/handler_collection.go`；读者站 `frontend/app/pages/collections/` 与顶栏第四项 `frontend/app/utils/chrome.ts`。
_Avoid_: 「专辑」「专栏」「系列」（同义词，一律写合集）；用「合集」指用户自己的收藏夹（那是 `favorite_models`，与合集无关）；用「合集」指 ADR 归档（旧文档合集已删除，不是这个功能）。

**项目（project）**：
读者站顶栏第五项所指向的内容实体，与「合集」是**两套独立数据、两个入口**（合集仍在第四项）。在内容语境下「项目」专指这个实体：它的列表页、卡片、空态文案一律写「项目」，不混用「合集」字样；页面版式与组件复用合集的读者侧实现，但数据来源独立。
易混：`backend/conf/site/enter.go` 的 `Project` 段是**站点项目配置**（站点项目名 / 图标 / 前端入口路径），契约字段 `project_title` 属站点配置域，不是内容实体；文档里「本项目 / 这个软件项目」一律指**本仓库**，写作时改成「本仓库」。
位置：表 `project_models` 与 `project_outline_node_models`（收录与层次由「项目目录树」承载，旧中间表 `project_article_models` 已下线，#225 之后代码不再登记它、生产库由部署时手工 DROP）；接口 `GET /projects`、`GET /projects/{id}`、`GET|PUT /projects/{id}/outline-tree`；读者站 `frontend/app/pages/projects/`、后台「项目管理」与树编辑器。读者侧版式与合集复用（同网格、同卡片、同空态），数据来源与表各自独立。
_Avoid_: 用「项目」指站点项目配置或本仓库；用「项目」指顶栏第四项的「合集」；把两者当成同一份数据的两个入口。

**合集目录树（collection outline）**：
合集内部的**层次与顺序**：由「文件夹节点」（只分组、不可阅读、不可点击）与「文章节点」（指向一篇文章）组成，可任意深度嵌套。一篇文章可以同时出现在多棵树里，所以"属于哪棵树"是**节点**的属性，不是文章的属性（同一棵树内最多一个节点）。读者侧合集详情页就是这棵树——点文章节点跳到阅读页并带 `?from=collection:<id>` 来路；阅读页左侧显示同一棵树（当前节点高亮 + 上一篇/下一篇），窄屏收进「目录」抽屉。后台用一个树编辑器编排。
位置：表 `collection_outline_node_models`（`owner_id` / `parent_id` / `kind` / `title` / `article_id` / `sort_order` / 软删）；接口 `GET|PUT /collections/{id}/outline-tree`；后端 `internal/article/domain/outline`（两个实体共用的纯规则）、`internal/article/app/named_outline.go`、`adapter/mysql/named_outline_repo.go`、`adapter/http/handler_named_outline.go`；读者站合集详情页与阅读页左栏、后台合集编辑弹窗的树抽屉。取舍见 [ADR-0019](./docs/adr/0019-named-outline-trees-as-the-only-shape.md)。
易混：文章内的标题大纲叫**标题大纲**（`ArticleTocAnchor`），不是合集目录树；「收录」现在就是"把一个文章节点挂到树上"，不再有第二份成员表。
_Avoid_: 「目录树」（旧正名，已退役：它曾指一张同时服务合集与项目的共用表，见 [ADR-0019](./docs/adr/0019-named-outline-trees-as-the-only-shape.md)）；「侧栏 / 目录组件」（那是标题大纲）；把文件夹当可读内容；把它与「项目目录树」当成同一份数据。

**项目目录树（project outline）**：
项目内部的**层次与顺序**：节点种类、嵌套规则、失效行口径与「合集目录树」共用一份纯规则，但数据各自独立、归属由表名表达。读者侧项目详情页就是这棵树——点文章节点跳到阅读页并带 `?from=project:<id>` 来路；阅读页左侧显示同一棵树，窄屏收进「目录」抽屉。后台用一个树编辑器编排。
位置：表 `project_outline_node_models`（`owner_id` / `parent_id` / `kind` / `title` / `article_id` / `sort_order` / 软删）；接口 `GET|PUT /projects/{id}/outline-tree`；后端 `internal/article/domain/outline`、`internal/article/app/named_outline.go`、`adapter/mysql/named_outline_repo.go`、`adapter/http/handler_named_outline.go`；读者站项目详情页与阅读页左栏、后台项目编辑弹窗的树抽屉。取舍见 [ADR-0019](./docs/adr/0019-named-outline-trees-as-the-only-shape.md)。
易混：文章内的标题大纲叫**标题大纲**（`ArticleTocAnchor`），不是项目目录树；读者侧版式与合集复用同一份组件，数据来源与表各自独立。
_Avoid_: 「目录树」（旧正名，已退役：它曾指一张同时服务合集与项目的共用表，见 [ADR-0019](./docs/adr/0019-named-outline-trees-as-the-only-shape.md)）；「侧栏 / 目录组件」（那是标题大纲）；把文件夹当可读内容；把它与「合集目录树」当成同一份数据。

**作者置顶**：
作者把自己的一篇文章钉在**个人主页**的置顶关系；只有作者本人能设置，与热门置顶是两套数据、两套存储。读者站与后台当前都**没有**消费点（用户页 / 个人主页的文章列表走搜索 type 3），接口保留但不在「显示」开关的读者读面清单内（ADR-0015 决策 4）。
位置：表 `user_top_article_models`、`GET /articles/top?user_id=`、`POST|DELETE /articles/top`、`backend/internal/article/domain/top`；规则 `domain.CanBeTopped`。
_Avoid_: 裸词「置顶」（两种置顶都要带限定语：热门置顶 / 作者置顶）。

**发布与展示开关（site.article 三布尔）**：
控制「非管理员能不能发布 / 能不能存草稿 / 非管理员作者的文章是否展示」的三个布尔，全部默认 `true`，后台同一张「发布与展示」卡片维护；判定在 app 层与读过滤处，不靠前端隐藏。
位置：`backend/conf/site/enter.go` 的 `Article`、`backend/config/site_default_settings.yaml`、`frontend_admin` 站点配置页；取值在 `internal/article/adapter/http/handler.go`（`writePolicy()` / `onlyAdminAuthors()` 每请求现读），判定规则在 `internal/article/domain/rule.go`（`CanBeSeenByReader`），生效点 `internal/article/app/`（`create.go`、`update.go`、`query.go`、`subdomain.go`、`interaction.go`、`hottop.go`）与 `internal/search/app/search.go`。
_Avoid_: 「站点模式」（已删除的 1 社区 / 2 博客，从未生效）；把「允许发布」当成「允许存草稿」。

**受限访客（guest / role=0）**：
鉴权层视同未登录的账号：能浏览公开内容，不能创建、发布、互动，也看不到自己的历史内容；`role=3` 与库里未入枚举的 `role=0` 同待遇。
位置：`backend/app/auth_verifier.go`（每请求重建身份的收敛点）、`backend/internal/article/domain/viewer.go` 的 `RoleGuest`。
_Avoid_: 把 guest 当普通用户（旧行为，已废）。

**浏览历史（view history）**：
读者"读过哪些文章"的个人记录：同一篇文章只留一条（再次浏览刷新时间并顶到最前），因此它是**最近一次浏览**的列表、不是流水账；数据只服务于本人，不参与推荐、不公开。保留期是**数据策略**：超过 90 天的记录由每日清理任务**软删**（与用户手动"移出历史"同一语义，可回滚），改动保留期要同步发布说明。
位置：后端 `backend/internal/article/domain/viewhistory`（`Retention = 90 天`）与 `backend/app/cron_wiring.go` 的每日清理任务；表 `user_view_article_history_models`（`UNIQUE(user_id, article_id)` + upsert）；接口 `GET /api/articles/history`（标题搜索 + `before_updated_at` / `before_id` 游标）、`DELETE /api/articles/history`（按 id 选删）、`DELETE /api/articles/history/all`（清空）——三条删除接口都是软删；读者站独立页 `frontend/app/pages/history.vue`（按日历天分组、搜索、清空、批量选删）。
_Avoid_: 叫它"浏览记录接口"（它是一个用户可见的数据域与页面，不是一组接口的别称）；把它当成流水账（去重后只保留最近一次）；说"历史永久保留"（90 天前的记录会被每日清理软删）。

**标签（tag）**：
全站共用的**主题词**：给文章补一句"讲的是哪一类东西"。它归**站点**所有、不属于任何作者——任何登录用户都能给自己的文章选标签，但只有管理员能新建、改名、调排序、停用与删除，作者对词库本身没有写权。与文章是**多对多**：一个标签能挂在多篇文章上，一篇文章也能有多个标签，但**一篇文章最多 5 个**（`domain.MaxArticleTags`；创建与编辑同一条校验，超过返回 `article.tag_limit_exceeded`）。标签是检索入口不是关键词堆：挂太多等于"什么都算"，反而搜不出来。**停用**是常规动作，停用后它不再出现在可选项里、已经打过它的文章不受影响；**删除**只对没有任何文章引用的标签开放，被引用时应改用停用。
位置：`backend/internal/article/domain/taxonomy/taxonomy.go`（`Tag`、`Usable`、`Disable`、`FilterUsable`）、`backend/internal/article/domain/tags.go`（`MaxArticleTags`、`ValidateArticleTags` 的归一化与数量上限）、`backend/internal/article/app/subdomain.go`（`ListTags` / `SaveTag` / `DeleteTags`）；管理后台的标签管理页与读者站发布页的标签下拉。取舍见 [ADR-0026](./docs/adr/0026-taxonomy-delete-semantics.md)。
易混：与「分类」是两个东西——标签是全站共享的词，分类是个人私有的分组容器；「分类管理」只指个人分类，标签那一侧叫词库 / 标签管理。与「拦截词 / 观察词」也不同：那是内容过滤用的词表数据，不是给作者选的。
_Avoid_: 把标签当"文章的私有关键字"（作者只选不建）；把「标签」与「分类」互换着说；把"停用"说成"删除"（停用不影响已打过的文章，删除只对零引用开放）；用"敏感词 / 词库"指代它（那是发布治理的两级词表）。

**分类（category）**：
**某个用户私有**的文章分组：一个分类只属于一个用户、只装这个用户自己的文章；一篇文章最多属于一个分类，也可以一个都不属于——那是**未分类**，不是一种"空分类"。**读是公开的**（任何人都能在个人主页按某人的分类看他的文章），**写只归作者本人**：新建、改名、删除都要校验归属，管理员也不代管别人的分类。删除分类的含义是"这些文章变回未分类"，**不是**"把这些文章一起删掉"。
位置：`backend/internal/article/domain/taxonomy/taxonomy.go`（`Category`、`BelongsTo`、`Rename`）、`backend/internal/article/app/subdomain.go`（`ListCategories` / `SaveCategory` / `DeleteCategories`）；读者站个人主页的分类栏与发布页的分类下拉。删除语义的取舍见 [ADR-0026](./docs/adr/0026-taxonomy-delete-semantics.md)。
易混：与「合集」「项目」不同——后两者由管理员维护，有顺序与层次；分类只有归属，没有排序与嵌套。分类也**不是**「标签」的个人版：同名分类在两个人名下是两个互不相干的分类，而标签名全站只有一条。
_Avoid_: 拿「分类管理」同时指代个人分类与全站词库（后者是标签）；说"公共分类 / 全站分类"（分类按用户唯一）；把"删除分类"理解成"删掉分类下的文章"；用「栏目 / 频道」叫它（频道页不在现行范围）。

---

## 十、读者站渲染与缓存

**渲染边界（rendering boundary）**：
读者站"哪些页面付服务端渲染代价"的白名单，唯一来源是 `frontend/shared/readerRenderingBoundary.ts`：服务端渲染只保留 `/` 与 `/article/**`（首页是站点门面，文章页靠它出分享卡片与被收录）；`/users/**`、`/search`、`/studio/**`、`/collections/**`、`/projects/**`（运营编排，不进首屏与匿名缓存）、`/history` 与 `/messages/**`（私人数据，不索引也不进匿名共享缓存）显式 `ssr: false`；`/articles` → `/search`、`/studio/history` → `/history` 由服务端 301 承担。`nuxt.config.ts` 的 `routeRules`、匿名 SSR 缓存的缓存范围、两道渲染边界门禁都从这张表派生；新增 SSR 页面必须先改 [ADR-0016](./docs/adr/0016-reader-rendering-and-cache-strategy.md) 再进白名单。
位置：`frontend/shared/readerRenderingBoundary.ts`、`frontend/nuxt.config.ts`（`routeRules`）、`frontend/test/gates/rendering-boundary.test.ts`。
_Avoid_: 把它当成"哪些页面能进缓存"（缓存范围从它派生，但缓存另受"匿名 / TTL / 整页 HTML"三条约束）；按页面随手加 `ssr: true` 或随手删 `ssr: false`。

**30s SWR（客户端 30 秒 SWR 缓存）**：
"先给旧值、后台静默刷新"的客户端内存缓存：**只有首屏（`cause === initial`）**在 30 秒内返回或重进时直接命中；手工 `refresh()` / 钩子刷新一律绕过缓存、真发请求（ADR-0016，否则 hydration 预热进缓存的匿名 payload 会让登录用户永远拿不到自己的用户态）。超过 30 秒先把旧值渲染出来，再后台刷新、界面不闪。TTL 30 秒、不落盘、不做 per-user 持久化；缓存键含路由参数（文章 id、分页、搜索词）；写缓存前剔除 `is_digg` / `is_favor` / `relation` 等用户私有字段。
位置：`frontend/app/utils/readerSwrCache.ts`（缓存实现）、`frontend/app/composables/useReaderSwrAsyncData.ts`（`useAsyncData` 接线）、`frontend/app/composables/usePagedResourceCache.ts`（分页列表接线）。
_Avoid_: 说它"持久化 / 离线缓存"（它只在本页内存里、刷新即空）；把服务端那层也叫 SWR（那层见「匿名 SSR 缓存」）。

**匿名 SSR 缓存（匿名服务端渲染缓存）**：
对匿名 SSR 结果的**进程内 30 秒缓存**。前提是 SSR 的 HTML 只含匿名内容（点赞/收藏/关注等用户态一律客户端获取），因此登录读者与匿名读者命中同一份缓存，不需要按 cookie 分流、也不会串号。缓存键只有 `pathname + search`，只存 200 + `text/html` + 不带 `Set-Cookie` 的整页响应，TTL 30 秒、内存表上限 500 条；响应头 `x-ssr-cache: HIT/MISS` 供验收与排障。缓存范围从「渲染边界」派生。
位置：`frontend/server/utils/ssrAnonymousCache.ts`、`frontend/server/plugins/ssrAnonymousCache.ts`（Nitro 的 `render:before` / `render:response` 钩子）；门禁 `frontend/test/gates/ssr-anonymous-cache.test.ts`、`ssr-anonymity.test.ts`。
_Avoid_: 说它"按用户缓存"或"登录用户单独一份"（违反 ADR-0016 约束 3，等于把共享缓存变成串号缓存）；用 `routeRules` 的 `swr` 表达它（Nuxt 渲染器注册在 `/**`，node-server 预设下写 `swr` 不生效、只给"已缓存"的假信号）。

**骨架优先（skeleton first）**：
路由切换时**不等数据齐才挂新页**：先用与真实版式同构的骨架占位（`LoadingSkeleton` 的文本条 / 卡片块；文章页另有 `ArticlePageSkeleton`），数据到达后逐块替换。SSR 与首屏 hydration 仍等首屏数据（HTML 不能缺内容），客户端跳转不 await。骨架只吃语义 token、**不做动画**——数据到了就该立刻被真内容替换。
位置：`frontend/app/components/common/LoadingSkeleton.vue`、`frontend/app/components/article/ArticlePageSkeleton.vue`；渲染环境判定在 `frontend/app/utils/readerRenderMode.ts`（`server` / `hydration` / `navigation`）；分页列表用 `usePagedResourceCache` 的 `initialLoad: block | background`。
_Avoid_: 把骨架当装饰动效（闪动 / 渐变不是它，它一秒都不该多留）；用「加载中…」文案代替结构占位（版式会跳）。

> 说明：本节四个词条出自 [ADR-0016](./docs/adr/0016-reader-rendering-and-cache-strategy.md)（已交付）；词条只定义概念，取舍（为什么只有首页与文章页保留 SSR、为什么两层缓存都取 30 秒、代价是什么）见该 ADR。

---

## 十一、私信与会话

**消息中心（message center）**：
读者站的顶级页面 `/messages`，把读者可能收到的消息并列为**五个子项**：评论与回复、点赞与收藏、系统通知、全局通知、私信；五个子项各是独立路由（`/messages/{comments,digg,system,global,chat}`，入口 `/messages` 自身落到默认的「评论与回复」）。它不拥有自己的数据：每个子项只是对应模块列表的一个视图；未读数取统一的未读汇总（`GET /api/sitemsg/user` 的五个字段）。
位置：读者站 `frontend/app/pages/messages/**` 与顶栏入口（悬浮展开五子项、子项右侧显示未读数，窄屏收进图标 / 折叠面板）；旧入口 `/studio/inbox` 按 `tab` / `group` 语义重定向到对应子项。后端不新增消息表，只复用 `internal/notification` 与 `internal/chat`。
_Avoid_: 把「消息中心」当作私信页的新名字（私信只是它五个子项之一）；继续用「消息中心」指 `/studio/inbox`（那是旧位置，已迁移并重定向）。

**陌生人私信（stranger DM policy）**：
是否允许陌生人给我发私信由**两级**决定：站点总闸（`site.chat.stranger_msg_enabled`，缺省显式关闭）**且**接收方个人开关（账号设置里的「允许陌生人给我发私信」，默认开启）。任一关闭即拒绝；自己发给自己、双方已有关注或既存会话关系时不做陌生人判定。拒绝时判定结论带**哪一级**：站点级与接收方级各有错误码（`chat.stranger_disabled` / `chat.recipient_stranger_disabled`）与不同文案，不把"对方不想收"说成站点策略。
位置：`backend/internal/chat/domain/chat.go` 的 `StrangerPolicy`（`CheckStranger` 带接收方 id、返回 `StrangerVerdict`）、`backend/internal/chat/module.go`（两级取值）、读者站账号设置页的隐私区、`PUT /users/info` 的可选字段 `stranger_msg_enabled`。
_Avoid_: 说它"只由站点开关决定"（那是旧口径，已废止）；把"陌生人"理解成"没关注我的人"或"没聊过的人"之一——判定按既有关注/会话关系整体算，不是单一维度；把所有拒绝都归到站点级（接收方关掉自己开关时找管理员查不出任何问题）。

**屏蔽（block）**：
我对某个人的单向设置：只挡"对方发给我"（对方发送被拒），我仍能看到与他的历史会话。它只归我所有、方向性、可软删。
位置：`backend/internal/chat/`；表 `chat_block_models`。
_Avoid_: 把它与「拉黑」当同义词（拉黑还额外隐藏会话）；把它当成「陌生人私信」开关（后者是不特定对象的两级准入）；把它当成「会话软删」（后者只清自己那份会话视图，不挡对方发送）。

**拉黑（hard block / mute）**：
屏蔽的更强一级：既挡"对方发给我"，也让我看不到与他的会话（会话列表不出现）。同样只归我所有、方向性、可软删。
位置：`backend/internal/chat/`；表 `chat_block_models`。
_Avoid_: 把它与「屏蔽」当同义词（屏蔽仍保留历史会话可见）；把它当成「陌生人私信」开关或「会话软删」；说成双向生效（A 拉黑 B 不影响 B 那侧）。

**私信（direct message）**：
登录用户之间一对一发送的文本 / 图片消息；发送与接收双方各持一份会话视图，删除只影响自己那一份。它不是系统通知，也不是 AI 对话。
位置：`backend/internal/chat/`（`domain` / `app` / `adapter` / 模块装配 `module.go`）、接口 `/api/chat/*`、WebSocket `/api/chat/ws`；读者站 `frontend/app/components/inbox/InboxChatPanel.vue`（挂在消息中心的私信子项下）；表 `chat_msg_models` / `chat_msg_user_state_models` / `chat_session_models` / `chat_block_models`。
_Avoid_: 用裸词「消息」「聊天」指代私信（站内信、通知、AI 面板都叫消息）；把「站内信」当作私信（那是系统通知面板 `InboxSitePanel`）；把「捏捏」的 AI 面板当作会话。

**会话（chat session）**：
两名用户之间私信的**有序序列**，由双方 ID 双向一致地求出同一个 `session_id`（`domain.BuildSessionID`），因此 A→B 与 B→A 落在同一会话；会话有自己的软删与未读计数，删除会话只清自己那侧。
位置：`backend/internal/chat/domain/chat.go`、`adapter/mysql/chat.go` 的 `ListSessions`；表 `chat_session_models`。
_Avoid_: 把会话当成「消息列表」（后者是会话里的逐条内容）；把「会话」说成「对话窗口 / 聊天室」（前者是数据，后者是 UI）；把还没发出首条消息时的空占位当成另一种会话。

**会话可见集（session visible set）**：
某用户在某条会话里能看到的全部消息：`send_time` 在清空水位之上、未被本人删除，**包含自己发出的消息**（不是只算收到的）。会话列表、消息列表、整会话已读、消息中心角标与 30 分钟并账都消费同一份实现，不再各写一份判定式。
位置：`backend/internal/chat/adapter/mysql/visibility.go`（唯一实现）· `backend/internal/chat/adapter/mysql/chat.go`（消息列表与清空水位）· [ADR-0018](./docs/adr/0018-chat-dual-channel-http-write-ws-notify.md)。
_Avoid_: 旧名「会话可见与未读真相」（已退役，正名拆成「会话可见集」与「会话未读数」）；把「可见集」当成「未读数」（后者是前者的子集）；把它当成「会话列表」；只算收到的消息（自己发的也在可见集里）。

**会话未读数（session unread count）**：
会话可见集里再加一个条件——接收者是我、且消息状态未读——得到的条数；会话 badge、消息中心角标、整会话已读与并账必须给出同一个数。
位置：`backend/internal/chat/adapter/mysql/visibility.go`、`backend/internal/chat/adapter/mysql/unread_reconcile.go`、消息中心聚合（`backend/internal/notification`）· [ADR-0018](./docs/adr/0018-chat-dual-channel-http-write-ws-notify.md)。
_Avoid_: 旧名「会话可见与未读真相」（已退役，正名拆成「会话可见集」与「会话未读数」）；把未读数说成可见集；用推送增量或客户端缓存当真相；把站内信 / 系统通知的未读混进来。

**私信发送资格（chat send eligibility）**：
一次发送前必须判完的五项准入：站点总闸（`site.chat.stranger_msg_enabled`）、接收方个人开关、屏蔽 / 拉黑分级、按对限流预占、图片来源（仅图片消息）。判定点唯一，依赖不可用或查询异常一律失败关闭（拒绝发送），不存在"跳过这一项"的放行分支。管理员视图不过滤拉黑是**有意例外**，不属于发送资格。
位置：`backend/internal/chat/app/eligibility.go`（`sendGuard`）、`backend/internal/chat/app/service.go`（`Send`）、`backend/internal/chat/module.go`（五项依赖的装配）· [ADR-0018](./docs/adr/0018-chat-dual-channel-http-write-ws-notify.md)。
_Avoid_: 「发送侧风控」（旧名，已退役）；把发送资格说成「陌生人私信」（那只是其中两级开关）；依赖缺失时放行；把管理员视图的拉黑例外当成漏判。

---

**互动条（article action bar）**：
阅读页里点赞 / 收藏 / 评论 / 分享 / 底部五个动作的那一条**纯图标 + 数字**的按钮带。它有两个**互斥**形态：`aside`（≥1024px 落在右栏，五等分铺满 320px）与 `hero`（<1024px 挂在 hero 下方、随正文滚动）。两种形态是同一个组件、同一份 props，任何视口只出现一份可见；2026-11-04 起底部固定条整体退役（用户反馈过"底部多出一条同样的容器"）。
位置：`frontend/app/components/article/ArticleActionsBar.vue`（文案在 `utils/articleActions.ts`）、样式在 `frontend/app/assets/css/tailwind.css` 的 `.article-actions-bar*`。
_Avoid_: 说它是"工具栏"或"操作按钮组"（容易与编辑器工具栏混淆）；把它当成状态持有者（它只吃 props、只抛事件，真相在 `useArticleDigg` 与正文）。

**评论输入面板（comment composer sheet）**：
从**窗口底部居中滑出**的一块纸面，宽 `min(92vw, 640px)`，内含评论输入本体与唯一的提交按钮；面板外是一层**透明**点击捕获层（不是暗色遮罩，读者要一边看正文一边写）。三条关闭途径：点面板外、Esc、右上 ×。打开时不锁 body 滚动，上限 `60dvh`。它是**唯一**的评论撰写入口——评论区的内嵌 textarea 已退役，改成「去发表评论」按钮；互动条的「评论」与楼层「回复」也打开同一个面板。
位置：`frontend/app/components/comment/CommentComposerSheet.vue`（壳）+ `CommentComposer.vue`（输入本体），样式 `.comment-sheet*`。
_Avoid_: 叫它"弹窗 / modal"（它无遮罩、无居中卡片、不锁滚动）；把它与「去发表评论」按钮混为一谈（后者只是入口）。

**到底按钮（jump-to-end action）**：
互动条第五个动作，图标-only、无计数，点它滚到评论区起点（= 正文末尾，页脚不算内容）。它**只负责滚动**；"写评论"是「评论」按钮与「去发表评论」按钮的职责，两者语义不要混。
位置：`ArticleActionsBar.vue` 的 `data-action="bottom"`，滚动实现是页面里的 `handleScrollToEnd → scrollToComments`。
_Avoid_: 说它"跳到页脚 / 回到顶部"；把它的 aria 名称写成"评论"。

**计数账本（count ledger）**：
点赞 / 收藏数的**派生值**口径：这两个数不再靠增量累积，并账时用 `COUNT(关系行)` 直接覆盖整列（`digg_count` / `favor_count`）；两次并账之间，权威值 = `持久列 + Redis 增量`，增量是短命的、不参与持久化。视图数与评论数仍是另一套口径（`列 += 增量`）。并账周期是**运行期配置**（`site.reconcile.interval_minutes`，默认 30 分钟），文章计数与私信未读跑在同一个调度任务里、失败彼此隔离。权威值只有一个读入口（`app.CountLedger`）；旧的「每个读点各自把列与增量相加」是**被取代口径**。因此"临时 ±1"不会累积成漂移，CDC 实时并账是明确的非目标。
位置：`backend/internal/article/adapter/mysql/counter_flush.go`（并账）、`backend/app/cron_wiring.go`（任务装配与周期来源）、`backend/internal/article/app/ledger.go`（唯一权威读入口）；决策见 [ADR-0016](docs/adr/0016-reader-rendering-and-cache-strategy.md)。
_Avoid_: 把"列 + 增量"当成一处**读路径口径**（它只是账本主值的构成：读取一律经账本入口）；用"实时对账 / CDC 并账"描述它（那是被否掉的方向）；把并账周期写回代码常量。

---

## 十二、发布治理（闸门 / 配额 / 机审）

> **本节词条全部已交付**（对应 ADR-0021–0034）。词条只定义概念；各词条「位置」给出代码路径。

**发布质量闸门（quality gate）**：
"提交后先评分、分数够才允许继续"的这道**硬闸**，与人工审核是**两道彼此独立的开关**：闸门管"有没有资格进队列"，人工审核管"进了队列放不放行"。判定发生在提交那一刻，且必须在**数据库事务之外**（评分是一次 5–30 秒的模型调用，占着事务等于钉死连接池）。
放行条件是**木桶**：总分 ≥ 发布线（及格线 + 灰带）**且**六个维度**每一项**都 ≥ 及格线（见「木桶判定」）。
位置：概念见 发布治理设计评审 §2.1；决定见 [ADR-0023](./docs/adr/0023-quality-gate.md) 与 [ADR-0023](./docs/adr/0023-quality-gate.md)。
易混：它与「人工审核」不是同一条流水线的两段，而是可以分别开关的两道门；它也不是评分本身——评分是"给出分数"，闸门是"拿分数做决定"。
_Avoid_: 把「闸门」当成评分的同义词；说"提交即评分即发布"（中间还有一道分数判定）；把闸门判定写进事务里；说"总分够了就能发"。

**木桶判定（bucket rule）**：
发布质量闸门的放行口径（ADR-0023）：**六项都过线才放行，总分再高也不行**。理由是一次真实误判——两行祝福语在「清晰」「没有语病」上确实拿高分，加权平均后被长板抬过及格线并发布。灰带只加在**总分**上，维度下限就是及格线本身，两者不共用。
两个驳回理由因此相互独立：`gap` 只说总分差几分（被维度卡住时归零），`weak_dimensions` 只说哪几项没过线（分最低的排最前）。
位置：`backend/internal/article/app/quality_gate.go`（`judgeQuality` / `weakDimensions`）、`frontend/app/components/studio/StudioWritePublishDialog.vue`；决定见 [ADR-0023](./docs/adr/0023-quality-gate.md)。
_Avoid_: 把它叫「平均分判定」；以为调高及格线等价于木桶（短文本的高分集中在不衡量信息量的维度上，抬线拦不住）；把维度下限也加灰带。

**内容形态封顶（shape cap）**：
评分侧由代码（不是模型）执行的硬上限（ADR-0023）：正文不足 100 字或不足 3 个自然段 → `completeness ≤ 30`、`structure ≤ 45`、总分 ≤ 40；整篇基本是寒暄 / 祝福 / 致谢 / 链接 → 总分 ≤ 30、`completeness ≤ 20`；另有统一规则「总分 ≤ 最低维度 + 15」。它判的是**可数的硬事实**，语义宽严仍在策略文本里。
位置：`backend/internal/ai/scoring/ai_scoring_shape.go`；数字必须与 [`skills/scoring/SKILL.md`](./skills/scoring/SKILL.md) 的表格一致。
_Avoid_: 把它当成提示词的一部分（提示词只是请求，封顶是保证）；说"改 skill 就能关掉封顶"。

**评分策略 skill（scoring skill）**：
`skills/scoring/SKILL.md`，评分场景的运行时策略文本，经 `ai.scene_skills.scoring` 绑定注入提示词（与 moderation / jelly-voice 同一套机制）。分工固定：**代码管形状**（JSON 契约、维度键名、分档数字、形态封顶），**文本管宽严**（什么算值得发布、维度判据、反空洞规则）；两者冲突时以更严者为准。
摘掉绑定不会关掉底线：内置形态下限仍在提示词里，也不报错（否则一次配置手滑会让全站发不出文章）。
位置：[`skills/scoring/SKILL.md`](./skills/scoring/SKILL.md)、`backend/config/site_default_settings.yaml`、`backend/internal/ai/app/service.go`（`scenePolicy`）；决定见 [ADR-0023](./docs/adr/0023-quality-gate.md)。
_Avoid_: 把 JSON 形状写进 skill 正文；把 skill 当成"驳回话术库"。

**评分失败（score unavailable）**：
"没拿到可用分数"这一种结局：网络错、超时、429/5xx、返回非 JSON、JSON 里没有总分。它与「评分未达标」是**两个不同的错误码**——前者是系统没给出结论，后者是系统给出了"不够好"的结论。站点策略是失败关闭（拒绝本次投稿），但**因故障失败的投稿不消耗当日配额**。
位置：概念见 发布治理设计评审 §2.1 决策 5–7。
易混：低分（哪怕 23 分）**不是**评分失败，它是有效结论。
_Avoid_: 把"AI 给了低分"说成"评分失败"；把超时与低分报成同一个错误码。

**灰带（gray band）**：
发布放行线**之上**的一段缓冲：实际放行线 = 及格线 + 灰带宽度（默认 50 + 2），落在这条线下的文章不发布。灰带刻意做在阈值**上方**而不是上下各一半：只有把放行线整体抬出抖动量程，"同一篇文章今天能发、明天不能发"才不会发生（两侧各留一半，阈值正上方仍是一条会抖中窄缝）。文案按实际放行线算差额，明说"还差几分"。站点关了人工审核时，灰带**不**自动转人工，也不放宽阈值。
位置：概念见 发布治理设计评审 §2.1 决策 9 与 §七。
易混：灰带不是"宽容带"（不会偷偷把阈值降 2 分），也不是"待审区"（不产生审核任务）。
_Avoid_: 用灰带指代人工审核队列；说"灰带内可以发布"。

**投稿配额（submit quota）**：
每名普通用户每个自然日允许**提交**的次数上限（默认 15），用来把灌水成本关在门外。计量单位是**提交动作**而不是"发布成功的文章"：被打回也计，因为每次提交都会真实触发一次模型调用与一条审核任务。管理员豁免；因评分故障而失败的提交不计。刷新靠"按日期分桶的计数键自然过期"完成，不依赖定时任务。
位置：机制沿用私信的同名做法（`internal/platform/redis/redis_chat/risk_limit.go`）；概念见 发布治理设计评审 §2.3；决定见 [ADR-0022](./docs/adr/0022-submit-quota.md)。
易混：它不是"发布上限"（被打回也计），也不是"存草稿的上限"（草稿不消耗）。
_Avoid_: 把「投稿」与「发布」「存草稿」混用；说"每天能发 15 篇"。

**机审（moderation）**：
人工审核之前的**自动筛查**。改造前是三层，现在只剩两层（ADR-0032 决策 1）：
① ~~纯代码高危词匹配~~ **已退场**，词面命中改由「内容过滤」在落库前替换成 `*`，不再参与「放不放行」的判定；
② 从已有评分结果派生的风险标签（低分 / 维度塌陷 / 篇幅异常），**纯函数、不落库**；
③ 模型合规判定，花钱、有延迟，结论落一条「风险记录」。
①② 仍合并成一次**提交时的同步扫描**，但①只剩评分派生标签：命中 `medium` 及以上（低分）即直接拒（`REJECTED`，不给改，留 `risk_check` 复盘任务）；`none` / `low` 立刻以「已发布 + `pending_review`」落库，作者拿到「已发布」回执，只有第③层判 `clean` 才转 `visible`。③ 判 `suspect` / `violation` 但风险不足门槛、或重试一次仍失败，改回 `EXAMINING` 并建人工任务。站点「文章免审核」开启时仍是全部直接真发布。
位置：第③层与风险记录见 [ADR-0024](./docs/adr/0024-risk-models.md)，自动拒落点见 [ADR-0025](./docs/adr/0025-risk-gated-publish.md)；词面退场见 [ADR-0032](./docs/adr/0032-content-filter.md)；同步扫描见 `internal/article/app/submit_risk.go`、`submit_outcome.go`。
易混：它不是「内容过滤」——机审判「能不能发」，过滤改「文本长什么样」，两件事互不替代；② 也不是「再评一次分」（复用已有分数，零新增调用）；同步扫描与审核列表标红用的是同一份 `moderation.Evaluate`，口径不会漂移。
_Avoid_: 说「三层机审」还含词表那一层（那一层已退场）；把机审说成「三次 AI 调用」；说「标红只是给管理员看」（`medium` 及以上直接拒）；把风险标签当成文章的字段。
**待可见（pending review visibility）**：
`visibility_status` 的一个系统取值（不是新状态、不是新列，零 DDL 边界内）：文章状态已是 `StatusPublished`，作者立刻拿到"已发布"回执，但匿名访客与其他读者读不到——公开读面只认 `published + visible`。只有模型合规判定通过才转 `visible`；判存疑 / 判定失败则改回 `EXAMINING` 交人工。作者本人与管理员的既有可见性豁免不受影响。作者不能通过"改可见性"接口自己提前放行，管理员也不能手工 show 掉它（要放行只能走审核通过）。
位置：`internal/article/domain/status.go` 的 `VisibilityPendingReview`、`internal/article/domain/rule.go` 的 `CanSetVisibility`、[ADR-0025](./docs/adr/0025-risk-gated-publish.md)。
易混：它不是「审核中」（状态仍是已发布，只是对读者隐藏），也不是「用户主动隐藏」（那是 `user_hidden`，作者随时可改）。
_Avoid_: 说"已发布就一定公开可见"；把它当成第五个文章状态。

**内容过滤（content filter）**：
在**落库之前**跑的一层文本清洗（ADR-0032）：七个文本面（文章标题/正文、评论、昵称、**用户名**、个人简介、私信、合集标题/描述）命中词**默认**按 rune 等长替换成 `*` —— 唯一例外是昵称与用户名：它们改成**命中即拒绝**（改名请求不落库，返回 `user.name_blocked`），因为名字是身份标识，存成 `**` 既不告诉用户违规、又让他下次换个词继续试，替换后的文本才是唯一入库、入 ES、进通知、推 WS 的版本。公开面因此不可能出现命中词原文。
它**不是**审核：命中不拦人、不改变「能不能发」，只改写文本 + 记一条「关键词风险」交后台处置。过滤引擎在启动时按词表构建一次，词表保存后原子重建（请求路径不构建）；构建失败让进程启动失败 —— 无过滤上线等于裸奔。
位置：`backend/internal/platform/contentfilter`（引擎与归一化）· `backend/internal/filter`（命中记录与风险页读面）· 配置段 `content_filter`（第 11 段，只给后台读写，匿名端点不返回）；它的**配置面**（词表与白名单的编辑页）叫「关键词过滤」，见 十五、后台信息架构；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：它与「机审」分工不同——过滤改文本、机审判放行；与「运行时策略文本」也不同（词表是数据、走运行期配置热改；策略文本是规则、走代码版本）。
_Avoid_: 说「命中即拒」（那是已退场的旧口径）；把过滤放在前端（前端代码公开，等于把词表送人）；说「原文还能恢复」（**不存原文快照**，误报只能删除或忽略）。

**发布链路（publish chain）**：
文章从"提交"到"读者可见"之间，机器判据按顺序跑的三环：**关键词 → 质量 → AI 合规判定**。
**串行且短路**（ADR-0037）：任一环给出「不由机器放行」的结论，后面几环**根本不跑** ——
不再评质量、不再调模型、不再扣额度。短路不只是省钱：它让「这篇为什么没过」只剩一个
原因，作者不会收到三条并行判定互相矛盾的理由。
三环的开关分别在两个运行期配置段：关键词在 `content_filter.auto_dispose`，另两环在
`site.article`（`score_enabled` / `ai_compliance_enabled` / `ai_failure_action`）。
位置：`backend/internal/article/app/filter.go`（第①环的事实与档位）、`submit_pipeline.go` /
`publish_policy.go`（同步落点与策略分流）、`publish_judge.go`（②③环编排）、
`backend/app/publish_judge.go`（发件箱薄适配器）。
易混：它不是「机审」的同义词——机审是历史口径下的三层自动筛查，第①环已从"拦人"改成
"改文本 + 定处置"；也不是「人工审核」（那是队列，不是链路）。
_Avoid_: 说三道闸门"并行判定"；在短路之后"顺便补个分数"；把命中处置当成链路之外的设置。

**命中处置（hit disposition）**：
关键词命中之后文章去哪的三档（ADR-0037）：`release` 打星照常发布、`draft` 退回草稿、
`reject` 落「已拒绝」。拦截档三档全开，观察档只有 `release` / `draft`（观察词是误报代价
低的词，拒发它们等于把"加微信"写成违规内容）。
三档都**不泄露命中词**：作者看到的是一句固定话术，理由里不带词、不带档位、不带类目。
`draft` 与 `reject` 的差别是**能不能改**：草稿可改可重投（但提交配额不归还），已拒绝
是终局。改造前的 `mask` 与 `release` 同义，读面就地映射、保存时升级。
评论面只有两档语义：`release` 打星，其余**一律拒收**（评论没有草稿态，也没有申诉通道）。
位置：`backend/conf/conf_content_filter.go`（`ContentFilterAutoDispose.Effective` / `EffectiveContentFilterAction`）、
`backend/internal/article/app/filter.go`（`dispositionAfterFilter` / `maxDisposition`）、
`backend/internal/comment/app/service.go`。
易混：它与「内容过滤」不是一回事——过滤改文本，处置定"这篇去哪"；「打星」是 `release`
的结果，不是处置本身。
_Avoid_: 说"命中即拒"（那是 `reject` 一档）；把 `draft` 说成"进待审队列"（它是草稿，不进
队列）；用处置值当素材分类（档位是数据，处置是决策）。

**质量评分开关（score switch / `score_enabled`）**：
`site.article.score_enabled`，控制"全站要不要产生与显示文章评分"。它是**总开关**：
关掉之后三条产生路径全停（提交时同步评分、后台重评、发布判定补算），读者站文章页 /
写稿页 / 审核队列不再显示任何分数，评分接口统一定 `article.score_disabled`。
它与「发布质量闸门」是父子关系：**关掉评分必然关掉闸门**（没有判据的闸门只会把
所有投稿拒掉），后端在归一化时强写 `quality_gate.enabled=false`，不依赖前端置灰。
历史分数**不删**：重新打开即恢复显示——开关管的是"产生与显示"，不是"销毁"。
位置：`backend/internal/site/app/service.go`（`normalizeArticle`）、
`backend/internal/ai/adapter/http/handler.go`（三个 type 统一关）、
`frontend/app/pages/article/[id].vue`、`frontend/app/pages/studio/write.vue`。
易混：它不等于「质量闸门」（闸门是"拿分数拦人"，它是"要不要有分数"）；也不等于
「AI 总闸」（那管服务端能不能调模型，含摘要 / 搜索向量 / 合规判定）。
_Avoid_: 关掉评分后把闸门留着开；只隐藏界面不改接口；把历史分数一并删库。

**AI 合规判定（AI compliance check）**：
发布链路的第③环：把文章交给模型判 `clean` / `suspect` / `violation`，结论落一条风险
记录，只有 `clean` 才转 `visible`。开关 `site.article.ai_compliance_enabled` 关掉之后，
**质量过线的文章直接对读者可见**，不留合规结论（审核列表「合规」列显示「未判定」），
事后「AI 判违规自动撤下」对它不生效。
它与「文章免审核」（`skip_examining`）落点相同（提交即可见）但语义不同：前者是**常态
配置**，后者是**临时放行**；两者合并到同一个代码分支，避免两份几乎相同的判定散落两处。
它也与「AI 总闸」（`site.ai.enable`）不同：总闸管"服务端能不能调模型"，关掉之后这一环
根本无从谈起（装配层按 `aiService == nil` 走「AI 不可用落点」）。
位置：`backend/internal/article/app/publish_policy.go`（`NeedsAsyncJudge`）、
`backend/internal/article/app/submit_outcome.go`（`decideSubmit`）、
`backend/internal/article/app/publish_judge.go`（`continueAfterQuality`）、
`backend/internal/article/app/compliance_transition.go`。
易混：它与「质量闸门」不是一回事（闸门判"文章够不够好"，它判"文章合不合规"）。
_Avoid_: 把"关掉合规判定"说成"判定失败也放行"；把总闸与这一项混成一个开关。

**AI 不可用落点（AI failure action / `ai_failure_action`）**：
AI 合规判定**调用失败**（未装配 / 报错且重试一次仍失败）时文章去哪，四档：`manual`
转人工（默认）、`hold` 保持审核中次日重投、`draft` 退回草稿并通知作者、`release` 直接
放行并落「未判定」+ 警告日志。
边界是这条概念的全部难点：它**只支配"调用失败"**。模型给出结论（哪怕 `suspect` 或低
风险 `violation`）是**结论**不是失败 → 仍转人工；当日额度用尽是另一种原因 → 固定
`hold`（重试注定再被拒、还会白扣一次）；连续三次拿不到分数 → 仍转人工。
`release` 是临时兜底：放行的文章没有合规结论，"事后自动撤下"对它不生效，所以日志必须
点名"这是兜底不是判过"。
位置：`backend/internal/article/app/publish_judge.go`（`settleAIFailure`）、
`backend/internal/article/app/publish_policy.go`（`EffectiveAIFailureAction`）、
`backend/conf/site/enter.go`（四档常量 `AIFailureManual/Hold/Draft/Release`）。
易混：它与「评分失败」不是一回事（评分失败走转人工，不看这一项）；也不是"重试策略"
（重试次数固定一次，这一项决定的是重试之后）。
_Avoid_: 让它支配模型结论或额度用尽；把 `release` 当成"判过了"；给额度用尽也配放行。

**拦截词 / 观察词（block word / watch word）**：
内容过滤词表的两档：**拦截词**命中在风险页标红，**观察词**命中标黄。两档都是**运行期数据**（运营在后台热改，改完下一次读取立即生效）；两档**都替换**成 `*`，颜色只用于风险页的轻重区分与排序。档位按类目默认：毒品/枪支、涉政、暴恐、假证发票、诈骗 → 拦截；赌博与色情里的宽泛推广词 → 观察。
词表默认是 Apache-2.0 开源词库的类目子集（**双字起**：单字词与纯拉丁串不入表，但**有类目证据时例外**——`k粉` 这种 1 个中文字 + 拉丁的完整词要保留），配**两层白名单**（两层命中都仍记一条风险，只是不替换；见下条）。**默认不按条数截断**：全量导入（2026-11-22 实测 6 万条时引擎构建 0.7s、RSS 135MiB，截断只会砍掉主干、留下变体）。**涉政与暴恐类只进数据库**，不进仓库、不进默认配置、不进日志。

**词级白名单 / 短语白名单（word whitelist / phrase whitelist）**：
内容过滤白名单的两层，区别不在机制而在**你愿意放弃多少拦截力**。引擎只认「整段被白名单包住才豁免」，所以：
- **短语白名单**（`content_filter.whitelist_phrases`）只豁免那一个说法 —— 加 `安全套接层`，SSL 术语不打星，**真写「安全套」照旧打星**；
- **词级白名单**（`content_filter.whitelist`）整个词都不再打星 —— 加 `独立`，"独立部署""独立进程"全都放过，等于**放弃这个词的拦截力**。
两层命中都仍记一条「关键词风险」（保留审计线索），只是不改写文本。
选哪层看一句话：**"这个词还该不该拦？"** 该拦 → 短语；不该拦（正常用法压倒性多）→ 词级。
边界：短语只覆盖**已知的连续写法**，新变体（`安全套接字层`）要另加一条；长短语会连带豁免其中出现的其它敏感词。
易混：与「拦截词 / 观察词」是两回事——那两档决定**标红还是标黄**，白名单决定**替不替换**；也**不是**"从词表里删掉"（词还在，参与匹配、照旧留痕）。
_Avoid_: 把高危词（`炸弹`、`安全套`）放进词级白名单（真内容就再也不打星了）；拿整句话当短语；以为白名单能让"跨词粘出来的碎片"（`告长期`）自动消失。
**必需类目（required category）**：
词库里**必须非空**的类目，当前是 `politics` 与 `violence` 两类 —— 它们按 ADR-0032 决策 8 只进数据库、不进仓库，所以"仓库全绿 + CI 全绿 + 后台显示几万条"完全可能是这两类各 0 条（2026-11-22 生产就是这样，六个文本面当时对涉政内容完全不拦，没有任何环节报错）。
判据只有一处：`contentfilter.RequiredCategories`。启动与保存词表时打 `Warn`、`-filter-coverage` 体检命令、后台「内容修改与发布 → 关键词过滤」页的红条（由后端下发 `missing_required_categories`）都读它。
易混：它不是"七个类目都要检查"—— 只有这两类被硬性要求；其余五类缺了会在导入报告里体现，不单列红灯。
_Avoid_: 说"七个必需类目"（错，判据只有两类）；让前端自己再抄一份类目清单（同一件事两个真相，红条会在一台机器上安静、在另一台上尖叫）。
位置：`backend/config/site_default_settings.yaml`（非涉政种子）· `backend/internal/platform/contentfilter`（匹配与归一化）· 后台「内容修改与发布 → 关键词过滤」（词云维护）；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：它不是「敏感词库」这种单一清单（两档是两个不同档位）；也不是代码常量（它在运行期配置里）。
_Avoid_: 把两档说成「阻断级 / 观察级」（旧名，已随词表机审退场）；以为观察词「只标红不替换」；把词表提交进仓库（尤其涉政类）。

**关键词风险（content filter hit）**：
内容过滤命中一条就记一行：文本面、内容 ID、用户 ID、命中词与档位 / 类目、命中位置前后 20 字的上下文片段、处理状态、处理人 / 时间 / 备注、保留 90 天。它是**唯一能看到「谁在什么内容里命中什么词」的地方**，后台「审核 → 关键词风险」按文本面 / 状态 / 用户筛选，处置动作为删除内容、忽略、封禁、禁言。
**不存原文**：原文在落库前已被替换，记录里只有上下文片段；因此**误报不可恢复**。处置里的「删除内容」对文章 / 评论 / 合集是软删（可回滚），昵称 / 简介是「重置资料」（昵称改成「问题昵称 + uid 末 4 位」、简介清空）。私信面没有可删实体，只能忽略。
位置：`content_filter_hit_models` · `backend/internal/filter`（domain / app / adapter）· 后台 `frontend_admin/app/pages/review/content-filter.vue`；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：它与「风险记录」是两个不同的表——风险记录是一篇文章的**模型**合规结论，关键词风险是一条**词面**命中的审计；两者互不覆盖。
_Avoid_: 说「风险记录」时指它（会与模型合规结论混淆）；以为命中记录里能找回原文。

**禁言 / 封禁（mute / ban）**：
两种**账号级**处置（ADR-0032 决策 8、10）。**禁言**只拦发布类动作（发文、投稿、评论、私信、改昵称与简介），登录、浏览、点赞、收藏照常；带时长（单次处置参数 1–365 天、缺省 7），到期按**惰性判定 + 每小时对账**自动恢复，管理员也可提前解除。**封禁**等同于账号禁用（登录与发布都被拦、会话吊销），要人工解除。
位置：`user_models.mute_until` · `internal/user/domain`（`IsMuted` / `CanPublish`）· `POST /users/admin/unmute` · 风险页处置动作 `mute` / `ban`；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：禁言不是「禁止登录」（那是封禁）；封禁沿用后台账号页既有口径（`status=3`），不是新增的第三种状态。
_Avoid_: 把禁言做成永久（它有到期时间）；说「禁言 = 登不上」。
**风险记录（risk record）**：
一篇文章**最近一次**模型合规判定的结论：结论档（干净 / 存疑 / 违规）、风险级别、命中的类别与依据、判定时的策略版本与模型名。它只存"当前结论"，不存历史；审核列表的红点从它读，文章表与审核任务表**都不加列**（零 DDL 硬约束）。
位置：概念见 发布治理设计评审 §四；决定见 [ADR-0024](./docs/adr/0024-risk-models.md)；自动拒与落点见 [ADR-0025](./docs/adr/0025-risk-gated-publish.md)。
易混：它不是「评分记录」——评分判"写得好不好"，风险记录判"能不能发"；两者可以互相矛盾（评分 82 但命中违规），矛盾时以风险结论为准。
_Avoid_: 把它当成文章的 `risk_level` 列；把它的历史价值当成已实现（刻意不存历史）。

**运行时策略 skill（`skills/`）**：
放在仓库根 `skills/<name>/SKILL.md`、随产品进程**启动时读盘**并注入模型调用的文本策略。格式遵循 **Agent Skills 开放规范**（`name` + `description` 为必填，可选 `license` / `compatibility` / `metadata` / `allowed-tools`；`name` 必须等于父目录名），**不自造字段**——产品私有信息只写进 `metadata`（`map[string]string`），这样同一份 skill 脱离本项目也能被任何兼容客户端直接使用。"哪个场景用哪份 skill"是**产品接线**，写在运行期配置里，不进 skill 本体。读不到、格式不合规、或引用了未知场景，一律**启动失败**，不存在内置兜底文本；版本号取 SKILL.md 字节哈希，落进调用记录。
位置：目录形态、加载器契约与校验规则见 发布治理设计评审 §五；决定见 [ADR-0021](./docs/adr/0021-runtime-policy-skills.md)；规范见 <https://agentskills.io/specification>。
易混：它与 `AGENTS.md` 里那套「Agent skills」**格式相同、消费者不同**——那三个 `docs/agents/*.md` 是编码 agent 读本仓配置的入口，`skills/` 里这两份是产品运行时读的策略文本；与「拦截词 / 观察词」分工也不同（词表是数据、走运行期配置热改；skill 是规则、走代码版本）。
_Avoid_: 把它叫「prompt 目录」（它不只装 prompt 片段，还带规范校验与版本）；在 frontmatter 里自造 `applies_to` / `version` 这类顶层字段（规范只允许 `metadata` 承载私有信息）；在代码里再写一份兜底文案。

---

## 十三、关注关系

**关系视图（relation view）**：
关注关系的三个视图：**关注**（我关注了谁）、**粉丝**（谁关注了我）、**互关**（两者交集）。三者是同一份关系数据的不同方向，共用一个读端点 `GET /api/relations?type=follow|fans|mutual`、同一套分页与同一种条目形状 `RelationItem`（`user_id` / `nickname` / `avatar` / `abstract` / `follow_time` / `relation`）；互关由服务端**先筛后分页**，不是取一页回来再过滤。
位置：`backend/internal/social/`（`domain.RelationKind`、`RelationItem`、`Follow.Counterpart`；`adapter/mysql/follow.go` 的 `ListRelations` / `CountRelations`）；个人中心页 `frontend/app/pages/studio/relations.vue`（顶栏切三视图 + 计数徽标，卡片 `components/social/RelationCard.vue`）；公开主页 `/users/[id]` 的关注 / 粉丝分栏复用同一端点且只读。
_Avoid_: 说「关注列表」和「粉丝列表」是两个接口（那是旧口径，已合并）；以为互关是第三份数据（它是关注与粉丝的交集，`follow ≥ mutual`、`fans ≥ mutual`）；在客户端筛互关（每页条数与 `has_more` 都会失真）。

**移除粉丝（remove fan）**：
把「某人关注我」这一条关系**单向**删掉：对方不会收到通知，之后仍可再次关注；我关注的人不受影响。持久化上与「取消关注」是同一个操作的两个语义（`Unfollow(followed, fans)` 的参数顺序不同），统计按同方向回滚（他的关注数 -1、我的粉丝数 -1）。只有我本人能做，且入口只在个人中心。
位置：`DELETE /api/relations/fans/{id}`（`backend/internal/social/app/service.go` 的 `RemoveFan`）；错误码 `follow.fan_not_found`（「该用户不是你的粉丝」）；前端入口在关系卡片的「更多」菜单里，点击先二次确认。
_Avoid_: 把它当「拉黑」（拉黑还禁止再次关注、双向隐藏，本仓目前只有私信侧的屏蔽 / 拉黑）；把它当「取消关注」（那是我对别人的动作）；以为它会通知对方。

---

## 十四、图片与审核

**图片审核状态（image audit status）**：
一张图能不能给人看的机读状态，七个取值：`unknown`（历史行，没有结论）/ `pass`（通过，可展示）/ `deleted`（已删除）/ `orphaned`（记录在但对象没了）/ `review`（机审疑似，等人工）/ `block`（违规，终局）/ `pending`（还没有任何结论）。**未过审不给地址**：非 `pass` 时对外响应里的 `url` 一律是空串，前端画「审核中」占位。`block` 不可逆，任何通道都不能把它改回 `pass`。
位置：`backend/internal/media/domain/{image.go,audit.go}`（`Status`、`Displayable()`、`Attachable()`、`CanTransition()` 严重度格与来源规则）、`backend/internal/media/app/{service.go,audit.go}`（唯一状态迁移出口 `applyTransition`）；契约里叫 `audit_status`（与任务状态 `status` 是两件事，见下一词条）；前端两端同源 `app/utils/imageUploadCore.ts`；后台队列 `/admin/review/images`。
_Avoid_: 把 `pending` 与 `review` 当成一回事（前者"没结论"、后者"等人工"；超时扫描只盯 `pending`）；把 `audit_status` 和 `status` 互相顶替；说"审核通过"却只看了任务状态 `ready`。

**上传任务状态（upload task status）**：
文件传完了没有：`pending` / `ready` / `failed`。它和**图片审核状态**是两回事——任务 `ready` 只说明"七牛上有这个对象、库里已经落了行"，不代表这张图能给人看。秒传命中时任务即刻 `ready`，审核状态另给。
位置：`backend/internal/media/domain/image.go`（`TaskStatus`）、`backend/internal/media/app/service.go`（统一对外快照 `UploadSnapshot`）；契约字段 `status`（秒传、确认、轮询三个响应都有），审核状态在同响应的 `audit_status` 里；前端两端同源 `app/utils/imageUploadCore.ts` + 薄适配器 `app/services/image.ts`。
_Avoid_: 用 `status=ready` 判断"能展示"（要看 `audit_status=pass` 且 `url` 非空）；把两者的取值混写进同一个 switch。

**图片样式派发（image style dispatch）**：
同一张图按尺寸档位给出不同 CDN 地址（列表 / 详情 / 头像 / 封面四档），档位对应可配置的七牛样式名，**不改文件、只改地址**。样式名填错时七牛返回 404 而不是回退原图，所以有 `POST /images/style-probe` 用同一张图逐档探活。
位置：`backend/internal/platform/imagedisplay/`（`Dispatch`、`StyleNames`）；`backend/internal/platform/storage/qiniu`（`Style` / `PrivateURL`，私有空间下样式后缀必须在签名**之后**追加，否则令牌失效、图片全 401）。
_Avoid_: 把样式当成"生成新文件"（它只是 URL 后缀）；上传时按档位各存一份（同一对象只存一份）。

**图片定形（image framing）**：
上传前在浏览器里把图裁成目标比例并降采样（头像 1:1 → 256×256，封面 16:9），**只上传定形后的新文件**，原图不入库；比例不合规时弹裁剪窗由作者自选露出区域，不存任何取景参数。
位置：`frontend/app/utils/imageShaping.ts` + `frontend/app/composables/useImageCropUpload.ts`（以及后台逐字节同源副本）；决策见 [ADR-0013](./docs/adr/0013-banner-framing-as-parameters.md)。
_Avoid_: 说"裁剪参数存库里"（不存；读侧固定居中）；把原图也传上去事后裁。

---

## 十五、后台信息架构

> 后台菜单的三级分组、路由与配置段的对应关系只在本文定义一次；"为什么这样分、否决了什么"见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)。

**关键词过滤（keyword filter）**：
后台那份"哪些词要被替换成星号"的**配置**：词表（拦截 / 观察两档）+ 两层白名单（词级 / 短语级）。它管的是"这个词还该不该拦"；命中了谁、要不要处置，那是**关键词风险**（下一条）。把命中词按等长 `*` 替换掉的那套运行期行为叫「内容过滤」（十二、），两者是同一个能力的"配置面"与"运行面"。
位置：运行期配置 `content_filter` 段（自己的具名端点，匿名不可读）；后台「站点配置 → 内容修改与发布 → 关键词过滤」（`/content/keywords`，原名「站点配置 → 内容过滤」，旧地址重定向过来）与「… → 关键词白名单」（`/content/keywords/whitelist`，2026-11-27 从词表页拆出，**两页共写同一段、保存只覆盖各自字段**）；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：它与**关键词风险**只差两个字——一个是你要去改的词表，一个是系统替你记下的命中与处置；两者都不是审核（都不拦人、不改变"能不能发"）。
_Avoid_: 把菜单或页面叫「内容过滤」（菜单已改名关键词过滤；段名 `content_filter` 与 ADR-0032 的标题仍用旧词，那是配置段与历史命名，不是页面名）；把它当审核队列（它没有队列，也不处置任何人）。

**关键词风险（keyword risk）**：
后台「审核 → 关键词风险」这一页与它背后那组记录：内容过滤命中之后留下的**命中与处置台账**（谁、在什么内容里、命中哪个词、处置了什么）。它**不是**词表——词表在**关键词过滤**。记录里都有哪些字段、四个处置动作分别意味着什么，见十二、发布治理的「关键词风险」词条；这里只钉菜单归属与两者的分界。
位置：后台「审核 → 关键词风险」（`/review/content-filter`，重组后仍留在这个组）；决定见 [ADR-0032](./docs/adr/0032-content-filter.md)。
易混：与**关键词过滤**互为里外——问"这词要不要拦"去关键词过滤，问"谁命中了、怎么处置"来这里。
_Avoid_: 把两者说成同一个页面或同一个功能；以为能在这里改词表；把「关键词风险」叫成「内容过滤」（后者是配置面 + 运行面，不是这页）。

**内容修改与发布（content editing & publishing）**：
「站点配置」下的三级分组（2026-11-27 起），放内容生产链的**配置**两步：**关键词过滤**（改：文本被怎么改写，含拆出的**关键词白名单**页）与**文章发布**（发：谁能发、发出来对谁可见、一篇能用几个标签）。生产链的第三步「文章审核」是**处置队列**，已回到「审核」组；审核**规则**（免审核 / 投稿配额 / 质量闸门 / 自动放行）独立成「文章审核设置」页，也是**本组的第四项**。
位置：`frontend_admin/app/utils/menu.ts` 的菜单树；路由 `/content/keywords`、`/content/keywords/whitelist`、`/content/publish`；决定见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)（第二版修订）。
易混：它不是「文章管理」（那组管内容本体 + 评论处置）；也不是审核队列（「文章审核」在「审核」组，那里管"这一篇怎么处置"，这里管"规则是什么"）。
_Avoid_: 把它叫「内容管理」或「文章管理」；把「文章审核」放回这一组（那是处置，不是配置）；说"这组里的页面属于某个 `content` 配置段"（页面在哪个分组，与它编辑哪个配置段是两件事）。

**验证码与通知（captcha & notification）**：
「站点配置」下的三级分组，放"消息发得出去的那条通道 + 它的人机验证"三页：**图形验证码**（渲染参数 + 总开关 + 各入口闸门）、**邮件**（凭据 + 邮箱登录 / 注册开关 + 发码限流与码有效期）、**短信**（与邮件同构：凭据 + 手机号登录 + 发码限流与码有效期）。三页各读写自己的配置段；「邮件」「短信」从站点配置的原位置移走后，这里是它们的**唯一入口**。
位置：后台「站点配置 → 验证码与通知」：`/site/captcha`、`/site/mail`、`/site/sms`；对应配置段 `captcha` / `mail` / `sms`（均无公开读），读者站要的布尔走「登录能力面」；决定见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)。
易混：它不是「全局通知」（那是给用户发运营公告的页面）；也不是「用户操作」那一组（那组管用户能不能登录 / 能不能私信，这组管消息走哪条通道、要不要人机验证）。
_Avoid_: 再把「邮件」「短信」挂回站点配置的原位置（唯一入口就是这一组）；把它叫「消息通知」；以为通道的登录开关还留在登录设置页（已按通道拆进各自的段）。

**登录能力面（login capabilities）**：
一个**公开只读**的小端点，只回答两件事：哪种登录方式现在可用、各入口要不要验证码。它是给读者站用的——表单该不该画"邮箱登录"按钮、该不该画验证码框，全靠它；它**只含布尔**，不含凭据、阈值、通道配置状态，所以 `mail` / `sms` / `oauth` / `captcha` 那几个含机密的段可以继续不公开。它是按通道拆段之后补上的那一小块公开面：这些开关不再住在可公开读的站点段里了。
位置：`GET /api/site/login_capabilities`（契约里是 `login_methods` 与 `captcha_required` 两组）；决定见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)。
易混：它不是站点段（`site`）的公开读——那是整段视图；也不是后台页面的数据源（后台读各段自己的具名端点）。
_Avoid_: 往里加"通道有没有配好""限流阈值""密钥掩码"（能力面一旦承载信息就变成泄漏面）；让读者站为了画验证码去读 `mail` / `sms` / `captcha` 段。

**发布判定（publish judge）**：
把文章推向"对读者可见"的那道**唯一**关口：评分 → 质量闸门 → 合规判定，按这个顺序在**一处**跑完，前一步没有结论就轮不到下一步。因此任何"把文章推向可见"的新逻辑都必须加进它内部，不能另起一个订阅者——否则"先闸门后放行"就只有约定、没有保障。
位置：`backend/internal/article/app/publish_judge.go`（`Service.JudgePendingPublish` 与未导出协作者 `publishJudge`）、`backend/app/publish_judge.go`（合成根里的 outbox 薄适配器）；相邻概念见十二、的「发布质量闸门」「机审」「待可见」；决定见 [ADR-0030](./docs/adr/0030-async-quality-gate.md) 与 [ADR-0023](./docs/adr/0023-quality-gate.md)。
易混：它不是「发布质量闸门」（闸门只是其中一步，评分与合规判定不归闸门管）；也不是"提交时的同步扫描"（那判断文章一开始该进队列还是直接拒）。
_Avoid_: 把它叫「质量闸门」或「合规判定」；说"闸门过了就会自动可见"（还差合规判定）；用"订阅者注册顺序"解释它的顺序（顺序必须是代码事实，不能只是注释里的承诺）。

**文章审核设置（article review settings）**：
「站点配置 → 内容修改与发布」下的第四页（`/site/article-review`，2026-11-27 从「文章发布」拆出、并放进内容组 —— 审核规则与"改词表 / 定发布线"是同一条内容生产链上的第三步），**文章侧**审核规则的唯一配置入口：**内容审核**（免审核开关）、**投稿配额**（一天能交几篇）、**发布质量闸门**（及格线 / 灰带 / 档界，木桶判定）、**质量达标自动放行**（下一条）。命中词的自动处置（下下条）住在 `content_filter` 段，因此跟着**关键词过滤页**的设置面板走，不在这页 —— 一个页面只碰一个配置段，避免"改完这页却要存那段"。它写的是 `site.article` 块，与「文章发布」**共用一个配置段**，所以保存走**字段级补丁**：两页各自只覆盖自己声明的字段。
位置：`frontend_admin/app/components/settings/SettingsArticleReview.vue`；路由 `/site/article-review`（**路由前缀仍是 `/site`**：它编辑的是 `site.article` 块，而菜单归属回答的是"谁在用这一页"，两件事分开）；`site.article` 的字段归属与读写会话见 `utils/runtimeConfigOwnership.ts`（`RUNTIME_CONFIG_SLICES`）与 `composables/useRuntimeSectionEditor.ts`；决定见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)（第二版）与 [ADR-0023](./docs/adr/0023-quality-gate.md)。
易混：与「文章审核」（`/review/article`）不是一件事——那一页是**队列**（这一篇批不批），这一页是**规则**（要不要审、审多严）。
_Avoid_: 把两页都叫「文章审核」；在「文章发布」页再放一份免审核开关（双入口必然漂移）；直接整段 PUT（会把兄弟页的字段写回旧值）。

**质量达标自动放行（quality auto release）**：
`site.article.quality_auto_release` 开关（默认关）。开启后，**发布判定**里质量闸门判定通过就不再等第③层 AI 合规判定，直接转 visible。它跳过的是"等 AI 判定"这一步，**不是**"判定失败也放行"：质量不达标（退回草稿）与拿不到分数（重试 → 3 次转人工）两条路径完全不受影响。代价：这类文章不留 AI 合规结论（审核页「合规」显示「未判定」），事后"AI 判违规自动撤下"的兜底对它不生效。
位置：`backend/app/publish_judge.go` 的 `judgePublish`（`verdict.Passed` 之后、`deps.compliance` 之前那一个分支）；`conf.Site.Article.QualityAutoRelease`；决定见 [ADR-0030](./docs/adr/0030-async-quality-gate.md) 的补丁段。
易混：与「免审核」不是一回事——免审核在**提交时**就直接 published+visible，连质量闸门都不走；自动放行是"走完质量闸门、跳过合规判定"。
_Avoid_: 说它等于"AI 判定通过后免人工"（现状本来就是 AI clean 后自动可见）；把它当成"AI 不可用时的兜底"（AI 不可用走的是失败关闭）。

**命中词自动处置（auto dispose of filter hits）**：
`content_filter.auto_dispose` 段里的两个动作：拦截档命中时"只打星（照常发布）/ 拒发"，观察档命中时目前只有"只打星"。默认两档都打星（与改造前逐字节一致）；`reject` 是显式 opt-in，且**只作用于文章标题 / 摘要 / 正文**（评论、昵称、私信、合集仍是打星）。拒发时文章**不落库**、不建审核任务、错误文案不含命中词，但**命中记录照旧写进关键词风险**（拒绝 ≠ 不记录）。
位置：`conf.ContentFilter.AutoDispose`；引擎侧 `platform/contentfilter` 的 `Hit.Masked`（是否真被打星，白名单覆盖时为 false）→ `filter/app` 的 `BlockTierMasked` → `article/app` 的 create/update 一处拒绝（`article.content_blocked`）；后台在**关键词过滤页 → 保留期面板**里的「命中词自动处置」卡（它与 `content_filter` 段同源，跟着词表页走，不在「文章审核设置」页 —— 那页只写 `site.article` 块）；决定见 [ADR-0032](./docs/adr/0032-content-filter.md) 的补丁段。
易混：与「发布判定」无关（那管质量与合规，这管文本里有没有不许出现的词）；与「关键词风险」的四个处置动作也不是同一层（那是**事后**对你记下的命中记录做处置，这是**落库前**的自动处置）。
_Avoid_: 把它说成"命中即拒"的全站规则（只有文章面生效）；用白名单覆盖的命中触发拒发（白名单命中不算 block 命中）；在评论面上开这个开关（本期不做，误伤代价太高且没有改稿再投的退路）。

**评论管理（comment moderation）**：
后台「文章管理 → 评论管理」页（`/articles/comments`，2026-11-27），管理端处置读者站评论的入口：五维筛选（内容关键词 / 用户 ID 或昵称 / 文章 ID / 时间区间 / 状态）+ 单条与批量删除 + **禁言**与**封禁**发布人 + 查看文章。删除与作者在文章页点「删除」走**同一套**业务逻辑（级联同根回复、清点赞、扣文章评论数），不是另一条路径。**删除解决这一次，封禁解决这个人**：禁言只拦发布类动作（登录、浏览、点赞照旧），封禁是账号状态置封禁并吊销会话。读者站文章页也给了行内删除入口，可见性 = 管理员 / 评论作者 / 文章作者（`domain.CanDelete`）。
位置：`frontend_admin/app/components/articles/CommentManager.vue`；后端 `GET /api/comments/admin/list`、`DELETE /api/comments/admin`、`POST /api/comments/admin/mute`、`POST /api/comments/admin/ban`（`internal/comment/{domain,app,adapter}` + `app/comment_wiring.go` 的账号处置桥接）；决定见 [ADR-0035](./docs/adr/0036-comment-moderation.md)。
易混：与「关键词风险」不同（那管文本命中）；与「用户管理」的封禁入口是**同一个动作**（这里只是从评论场景直达，改了账号状态就等于那边改了）。
_Avoid_: 把"删评论"当成"处理这个人"（删完还会继续刷，封/禁才治人）；在管理端另造一条绕过 `Service.Remove` 的删除路径（计数与级联会漂）；把「已删除」判据写成只看 `status`（软删只写 `deleted_at`，`status` 仍是 2）。

**站点界面（site appearance）**：
「站点配置」下的三级分组（2026-11-27），放"读者站长什么样"的两页：**装饰**（`/site/deco`）与**右栏卡片**（`/site/sidebar-cards`）。与「用户操作 / 验证码与通知」分开的理由是：那两组改的是"谁能做什么、消息怎么发"这类策略，这两页只影响外观，混在一起会让人以为它们也是开关。
位置：`frontend_admin/app/utils/menu.ts` 唯一路由注册表中的「站点界面」分组（装饰带 `slices: ['deco']`，右栏卡片是独立运营位、无运行时配置切片）；决定见 [ADR-0029](./docs/adr/0029-admin-nav-three-levels-and-site-split.md)（第二版）。
易混：与「媒体运营」（轮播 + 图片资源库）不同——那组管素材，这组管呈现层的开关与卡片。
_Avoid_: 把装饰挂回「站点配置」裸挂层；把右栏卡片算进运行时配置切片表 `RUNTIME_CONFIG_SLICES`（右栏卡片是独立运营位，不属于运行时配置段）。

---

## 维护规则

1. **什么时候新增词条**：一个词开始被多处代码或文档引用、且读者可能叫错它时（出现同义词、旧名、缩写）才加。一次性数字、某次故障的过程、实现细节都不进本文。
2. **什么时候改词条**：概念本身变了才改（比如 `ctype.ID` 底层类型变化、某个状态机增删状态）。代码搬目录只改"位置"那一行。
3. **选词原则**：同一个概念只留一个正名，其余写进 `_Avoid_`；"易混"只写原文有明确区分说法的那几对，不自行发挥。
4. **与 ADR 的分工**：**词条 = 概念是什么**（不含取舍）；**ADR = 为什么这么选、否决了什么、代价是什么**。ADR 在 `docs/adr/`（一条决策一个文件，编号连续；前后冲突只保留最新一条，旧策略删除、历史查 git）。词条正文引用 ADR 编号即可，不要把决策论证抄进来。
5. **不收什么**：一般编程概念（超时、错误类型、通用设计模式）、纯 UI 文案、会过期的数量指标（当前 CI job 数、覆盖率的即时数值）——数字写进文档或代码注释，本文只记录稳定概念。
6. **同步义务**：README 与 `docs/architecture/*` 不复制词条正文；首次出现处链回本文即可，避免两处定义漂移。


