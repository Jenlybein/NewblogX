# ADR-0033：验证码策略——邮箱发码明确拒绝与图形验证码可配置化

- 状态：已交付
- 日期：2026-11-17（已合并原 ADR-0012 邮箱验证码明确拒绝决策）
- 来源：邮箱发码静默失效事故 · 图形验证码可配置化自查 · 票 481 通道归位

## 背景与问题

1. **邮箱验证码静默失效**：旧 `emailCodeBridge.Send` 为防枚举在邮箱状态与用途不匹配时「返回 200 但不发信」，前端传错数字枚举时用户卡死在「已发送」却永远收不到信。
2. **图形验证码硬编码与单机内存存储**：旧图形验证码尺寸/长度/字符集（甚至含重复字母）与失败文案全写死在代码里、三条路由共用单开关、且存于进程内 `sync.Map`（重启失效、多副本必坏）。

## 决策

### 1. 邮箱验证码「发不出就明说」（原 ADR-0012 并入）

1. **前端只写用途名**：统一走 `sendEmailCode({ email, purpose })`（`register / resetPassword / bindEmail / login`），数字枚举只在 `frontend/app/services/auth.ts` 一处映射并从契约派生。
2. **后端明确报错，禁止「成功但不发」**：状态与用途不匹配直接返回 `user.email_registered` / `user.email_taken` / `user.email_unregistered`；`SendEmailRequest.Type` 强校验 `oneof=1 2 3 4`。
3. **频控排在状态校验之后**，使用独立错误码 `user.mail_too_frequent`（不与登录限流混用）。

### 2. 图形验证码后台可配置、按入口闸门、存储换 Redis

1. **第 12 段运行时配置 `captcha`**：收纳渲染参数（`driver`：`string`/`math`/`digit`、尺寸、长度、字符集、噪点、三项干扰线布尔、背景色、`max_skew`、`dot_count`）、`expire_seconds`、`fail_message`（≤80 字），以及总开关 `captcha` 与四个入口闸门（`captcha_login` / `captcha_email_verify` / `captcha_phone_verify` / `captcha_register`）。**本段无匿名公开读**；读者站通过 `GET /api/site/login_capabilities` 只读合取后的四个布尔位。
2. **归一化口径：越界必错、按驱动清零**：
   - `width` / `height` / `expire_seconds` / `length` 的 `0` 或空串回落默认；`noise_count` / `max_skew` / `dot_count` 的 `0` 为合法值；任何越界直接返回 `site.captcha_invalid`（点名字段与区间，不静默夹取）。
   - 字符集自动去空白去重（不足 2 字符报错），默认字符集去除 `0/O/1/I/L` 易混字符；不适用字段按驱动清零，但 `max_skew` / `dot_count` 保留原值。
3. **Redis 原子存储**：`captcha.NewRedisStore`（前缀 `blogx:captcha:`），TTL 每次生成现读配置，校验忽略大小写 + 去首尾空白且用 **`GETDEL` 原子取删**；仅在装配期 `infra.Redis == nil` 时降级 `TtlMemoryStore` 并打 warn，运行期 Redis 抖动不做自动降级，错误原文不透给匿名用户。生成与校验共用同一 store 实例。
4. **按入口挂 `CaptchaGate(scope)`**：分别挂在 `login` / `email_verify` / `phone_verify` / `register`（`register` 只挂 `POST /api/users/email/register` 且图形码在邮箱码之前；手机号登录注册共用 `/users/phone`，防护在发码步）；未知 scope 不校验。
5. **前端定时换图**：`GET /api/imagecaptcha` 回显 `expire_seconds`，`useCaptchaProof` 按 `expire_seconds - 5s`（下限 10s）自动刷新。

## 理由与已否决方案

- **否决邮箱发码静默防枚举**：正常用户被卡死的代价远高于个人站点的邮箱枚举风险。
- **否决图形验证码参数放 `site` 公开段 / 静默夹取越界值**：安全参数不得公开暴露，静默夹取会无声削弱防护。
- **否决运行期 Redis 抖动降级内存**：会导致双键空间与偶发永远校验失败。
- **否决中文点选型验证码 / 按入口独立图片参数**：维护成本与复杂度不成正比。

## 代价 / 不做什么

- 邮箱发码接口可被探测邮箱是否已注册（个人站点可接受）；
- 改图形验证码有效期只影响新生成的图；手机号注册无独立注册闸门；不含中文点选/音频验证码。

## 当前生效约束

1. 前端禁止手写邮箱验证码数字 `type`，只用 `sendEmailCode({ email, purpose })`；`emailCodeBridge.Send` 禁止存在「返回成功但不发信」的路径。
2. 运行时配置 12 段以 `sectionRegistry` 为唯一事实源；`captcha` 段无匿名公开读，读者站只读 `GET /api/site/login_capabilities`。
3. 图形验证码归一化越界必报 `site.captcha_invalid`；`noise_count` / `max_skew` / `dot_count` 的 `0` 合法且后两者切换驱动保留原值。
4. 验证码校验必须 `GETDEL` 原子取删、生成与校验共用同一 store 实例、TTL 现读配置；仅装配期无 Redis 降级 `TtlMemoryStore`。
5. `CaptchaGate(scope)` 判定 = `captcha.captcha && 对应闸门`，未知 scope 不校验；`fail_message` 每次校验现读。

## 相关代码与文档

- 邮箱验证码：`backend/app/user_wiring.go` · `backend/internal/auth/adapter/http/dto.go` · `frontend/app/services/auth.ts`
- 图形验证码：`backend/conf/conf_captcha.go` · `backend/internal/site/app/captcha.go` · `backend/internal/platform/captcha/` · `backend/internal/platform/http/middleware/captcha_middleware.go` · `frontend/app/composables/useCaptchaProof.ts` · `frontend_admin/app/components/settings/SettingsCaptcha.vue`
- 关联决策：[ADR-0020](./0020-config-section-registry-and-named-sections.md) · [ADR-0029](./0029-admin-nav-three-levels-and-site-split.md) · [配置分层](../architecture/configuration.md) · [GLOSSARY · 图形验证码](../../GLOSSARY.md)
