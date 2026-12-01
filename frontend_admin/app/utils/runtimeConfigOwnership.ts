/**
 * 后台运行时配置切片归属表与读写会话引擎（单一事实源）。
 *
 * 解决的问题：
 *   1. 16 个 `Settings*.vue` 曾经各自声明 `OWNED_BLOCKS` / `OWNED_ARTICLE_FIELDS`，
 *      分散在 4 处且没有互斥校验；
 *   2. 两份重叠的读-改-写补丁器（`siteSectionSave.ts` / `contentFilterSave.ts`）
 *      与两处内联补丁各自为政，导致 `SettingsAi` 整段覆写 `ai.enable`、
 *      `SettingsHitDisposition` 漏回填 `comment_action` 等真实缺陷；
 *   3. 10 个组件吞掉后端校验报错，只弹裸 `'保存失败'`。
 *
 * 这里收口为一张声明式切片归属表 `RUNTIME_CONFIG_SLICES` + 纯合并函数 + 窄传输端口
 * `RuntimeConfigTransport`（生产接 `$api`，测试接有状态内存 store）。
 */

import { isApiBusinessError, isApiTimeoutError } from '~/services/http/errors'
import type {
  AIRuntimeConfig,
  CaptchaRuntimeConfig,
  CommentHitDisposition,
  ContentFilterRuntimeConfig,
  ContentFilterRuntimeConfigPayload,
  DecoRuntimeConfig,
  HitDisposition,
  ImageGCRuntimeConfig,
  LogRuntimeConfig,
  MailRuntimeConfig,
  OAuthRuntimeConfig,
  SMSRuntimeConfig,
  SiteRuntimeConfig,
  StorageRuntimeConfig,
  WatchHitDisposition,
} from '~/types/api'

/**
 * 可读写的运行时配置段（与后端段注册表一一对应；已退役的 `upload` 段不再列出）。
 */
export type RuntimeSectionName =
  | 'site'
  | 'ai'
  | 'mail'
  | 'storage'
  | 'oauth'
  | 'sms'
  | 'log'
  | 'deco'
  | 'image_gc'
  | 'content_filter'
  | 'captcha'

/** 每段读响应的类型映射（全部派生自 openapi.d.ts）。 */
export interface RuntimeSectionDataMap {
  site: SiteRuntimeConfig
  ai: AIRuntimeConfig
  mail: MailRuntimeConfig
  storage: StorageRuntimeConfig
  oauth: OAuthRuntimeConfig
  sms: SMSRuntimeConfig
  log: LogRuntimeConfig
  deco: DecoRuntimeConfig
  image_gc: ImageGCRuntimeConfig
  content_filter: ContentFilterRuntimeConfig
  captcha: CaptchaRuntimeConfig
}

/** 每段写请求体的类型映射。 */
export interface RuntimeSectionWriteMap {
  site: SiteRuntimeConfig
  ai: AIRuntimeConfig
  mail: MailRuntimeConfig
  storage: StorageRuntimeConfig
  oauth: OAuthRuntimeConfig
  sms: SMSRuntimeConfig
  log: LogRuntimeConfig
  deco: DecoRuntimeConfig
  image_gc: ImageGCRuntimeConfig
  content_filter: ContentFilterRuntimeConfigPayload
  captcha: CaptchaRuntimeConfig
}

/**
 * 聚合端点 `PUT /site/article-review` 的请求体。
 *
 * 两子页共用一个端点：审核规则页传 `article`，关键词命中处理页传
 * `content_filter.auto_dispose`（三键齐传，同时兼容后端整对象与部分补丁两种口径）。
 */
export interface ArticleReviewUpdatePayload {
  article?: SiteRuntimeConfig['article']
  content_filter?: {
    auto_dispose?: ContentFilterRuntimeConfig['auto_dispose']
  }
}

/**
 * 窄传输端口（ADR-0001）：生产由 `$api` 适配器实现，测试由有状态内存 store 实现。
 */
export interface RuntimeConfigTransport {
  readSection<S extends RuntimeSectionName>(
    section: S,
    options?: { timeoutMs?: number },
  ): Promise<RuntimeSectionDataMap[S]>
  writeSection<S extends RuntimeSectionName>(
    section: S,
    payload: RuntimeSectionWriteMap[S],
    options?: { timeoutMs?: number },
  ): Promise<void>
  updateArticleReview(payload: ArticleReviewUpdatePayload): Promise<SiteRuntimeConfig>
}

/**
 * 6 万条词表整包下发时默认 15s 超时不够（2026-11-22 线上事故），
 * content_filter 段读写统一放宽到 120s。
 */
export const CONTENT_FILTER_TIMEOUT_MS = 120_000

/** ADR-0037：命中处置三键的默认值（改造前 `mask` 统一读成 `release`）。 */
export const DEFAULT_AUTO_DISPOSE: ContentFilterRuntimeConfig['auto_dispose'] = {
  block_action: 'release',
  watch_action: 'release',
  comment_action: 'release',
}

/** 读面归一化：拦截词三档（旧值 `mask` / 空串映射为 `release`）。 */
export function normalizeHitDisposition(raw: string | undefined | null): HitDisposition {
  if (raw === 'draft' || raw === 'reject' || raw === 'release') return raw
  return 'release'
}

/** 读面归一化：观察词两档（无 `reject`，旧值 `mask` / 空串映射为 `release`）。 */
export function normalizeWatchHitDisposition(raw: string | undefined | null): WatchHitDisposition {
  if (raw === 'draft' || raw === 'release') return raw
  return 'release'
}

/** 读面归一化：评论两档（`draft` 与 `reject` 等价于拒收，旧值 `mask` / 空串映射为 `release`）。 */
export function normalizeCommentHitDisposition(
  raw: string | undefined | null,
): CommentHitDisposition {
  if (raw === 'reject' || raw === 'draft') return 'reject'
  return 'release'
}

/** 归一化整块 `auto_dispose`（三键齐全，绝不漏 `comment_action`，绝不回退旧值 `mask`）。 */
export function normalizeAutoDispose(
  raw: Partial<ContentFilterRuntimeConfig['auto_dispose']> | undefined | null,
): ContentFilterRuntimeConfig['auto_dispose'] {
  return {
    block_action: normalizeHitDisposition(raw?.block_action),
    watch_action: normalizeWatchHitDisposition(raw?.watch_action),
    comment_action: normalizeCommentHitDisposition(raw?.comment_action),
  }
}

export type RuntimeSliceWriteEndpoint =
  | 'section'
  | 'article-review-article'
  | 'article-review-auto-dispose'

export type RuntimeSliceResync = 'none' | 'response' | 'reread'

interface BaseSliceDescriptor<S extends RuntimeSectionName> {
  section: S
  timeoutMs?: number
  writeEndpoint?: RuntimeSliceWriteEndpoint
  resync?: RuntimeSliceResync
}

export interface WholeSliceDescriptor<S extends RuntimeSectionName>
  extends BaseSliceDescriptor<S> {
  mode: 'whole'
}

export interface FieldsSliceDescriptor<S extends RuntimeSectionName>
  extends BaseSliceDescriptor<S> {
  mode: 'fields'
  fields: readonly (keyof RuntimeSectionDataMap[S] & string)[]
}

export interface BlockFieldsSliceDescriptor<
  S extends RuntimeSectionName,
  B extends keyof RuntimeSectionDataMap[S] & string = keyof RuntimeSectionDataMap[S] & string,
> extends BaseSliceDescriptor<S> {
  mode: 'block-fields'
  block: B
  fields: readonly string[]
}

export type RuntimeSliceDescriptor = {
  [S in RuntimeSectionName]:
    | WholeSliceDescriptor<S>
    | FieldsSliceDescriptor<S>
    | BlockFieldsSliceDescriptor<S>
}[RuntimeSectionName]

/**
 * 声明式运行时配置切片归属表（唯一事实源）。
 *
 * 每张设置页只通过切片 ID 读写自己拥有的段/块/字段：
 *   - 共享段（`site` / `ai` / `content_filter`）强制走读-改-写，保留兄弟页与无 UI 块
 *     （`site.about` / `site.project` / `site.reconcile`、`ai.scene_skills`）；
 *   - 同段切片必须两两互斥，由 `assertDisjointOwnership` 在单测守住。
 */
export const RUNTIME_CONFIG_SLICES = {
  // ── site 段（五片：三块 + article 拆两片） ──
  'site.basics': {
    section: 'site',
    mode: 'fields',
    fields: ['site_info', 'seo'],
  },
  'site.login': {
    section: 'site',
    mode: 'fields',
    fields: ['login'],
  },
  'site.chat': {
    section: 'site',
    mode: 'fields',
    fields: ['chat'],
  },
  'site.article.publish': {
    section: 'site',
    mode: 'block-fields',
    block: 'article',
    fields: [
      'allow_non_admin_publish',
      'allow_non_admin_draft',
      'show_non_admin_articles',
      'max_tags_per_article',
    ],
  },
  'site.article.review': {
    section: 'site',
    mode: 'block-fields',
    block: 'article',
    fields: [
      'skip_examining',
      'submit_daily_max',
      'quality_gate',
      'score_enabled',
      'ai_compliance_enabled',
      'ai_failure_action',
    ],
    writeEndpoint: 'article-review-article',
    resync: 'response',
  },

  // ── ai 段（四片：基础与外观 / 模型与路由 / 智能体与工具 / 额度与策略；scene_skills 只读展示原样往返） ──
  'ai.basics': {
    section: 'ai',
    mode: 'fields',
    fields: ['enable', 'assistant_enabled', 'nickname', 'avatar', 'abstract', 'quick_prompts'],
  },
  'ai.routing': {
    section: 'ai',
    mode: 'fields',
    fields: ['profiles', 'scene_routes'],
  },
  'ai.agent': {
    section: 'ai',
    mode: 'fields',
    fields: ['agent'],
  },
  'ai.quotas': {
    section: 'ai',
    mode: 'fields',
    fields: ['daily_limits', 'timeout_sec', 'max_input_chars', 'temperature', 'max_concurrent_runs'],
  },

  // ── content_filter 段（三片：词表+保留期 / 白名单 / 命中自动处置） ──
  'content_filter.words': {
    section: 'content_filter',
    mode: 'fields',
    fields: ['words', 'retain_days'],
    timeoutMs: CONTENT_FILTER_TIMEOUT_MS,
    resync: 'reread',
  },
  'content_filter.whitelist': {
    section: 'content_filter',
    mode: 'fields',
    fields: ['whitelist', 'whitelist_phrases'],
    timeoutMs: CONTENT_FILTER_TIMEOUT_MS,
    resync: 'reread',
  },
  'content_filter.auto_dispose': {
    section: 'content_filter',
    mode: 'fields',
    fields: ['auto_dispose'],
    timeoutMs: CONTENT_FILTER_TIMEOUT_MS,
    writeEndpoint: 'article-review-auto-dispose',
  },

  // ── 整段独占 ──
  captcha: {
    section: 'captcha',
    mode: 'whole',
    resync: 'reread',
  },
  mail: {
    section: 'mail',
    mode: 'whole',
  },
  sms: {
    section: 'sms',
    mode: 'whole',
  },
  oauth: {
    section: 'oauth',
    mode: 'whole',
  },
  storage: {
    section: 'storage',
    mode: 'whole',
  },
  log: {
    section: 'log',
    mode: 'whole',
  },
  deco: {
    section: 'deco',
    mode: 'whole',
  },
} as const satisfies Record<string, RuntimeSliceDescriptor>

export type RuntimeSliceId = keyof typeof RUNTIME_CONFIG_SLICES

/** 切片对应的段名。 */
export type SliceSectionName<Id extends RuntimeSliceId> =
  (typeof RUNTIME_CONFIG_SLICES)[Id]['section']

/** 切片对应的段响应类型。 */
export type SliceSectionData<Id extends RuntimeSliceId> =
  RuntimeSectionDataMap[SliceSectionName<Id>]

export interface OwnershipCheckResult {
  ok: boolean
  conflicts: string[]
}

/**
 * 校验归属表中指向同一配置段的切片是否两两互斥：
 *   1. 若存在 `whole` 切片，同段不得有其它切片；
 *   2. `fields` 切片声明的顶层键不得重叠，也不得与 `block-fields` 切片的 `block` 冲突；
 *   3. 同一 `(section, block)` 下 `block-fields` 切片声明的子字段不得重叠。
 */
export function assertDisjointOwnership(
  slices: Record<string, RuntimeSliceDescriptor> = RUNTIME_CONFIG_SLICES,
): OwnershipCheckResult {
  const conflicts: string[] = []
  const bySection = new Map<string, Array<{ id: string; desc: RuntimeSliceDescriptor }>>()

  for (const [id, desc] of Object.entries(slices)) {
    const list = bySection.get(desc.section) ?? []
    list.push({ id, desc })
    bySection.set(desc.section, list)
  }

  for (const [section, entries] of bySection) {
    const wholes = entries.filter((entry) => entry.desc.mode === 'whole')
    if (wholes.length > 0 && entries.length > 1) {
      conflicts.push(
        `段 ${section} 存在整段切片（${wholes.map((w) => w.id).join(', ')}）与其它切片共存`,
      )
      continue
    }

    const fieldOwners = new Map<string, string>()
    const blockFieldOwners = new Map<string, Map<string, string>>()

    for (const { id, desc } of entries) {
      if (desc.mode === 'fields') {
        for (const field of desc.fields) {
          const prev = fieldOwners.get(field)
          if (prev) {
            conflicts.push(`段 ${section} 字段 ${field} 同时归属 ${prev} 与 ${id}`)
          } else {
            fieldOwners.set(field, id)
          }
          if (blockFieldOwners.has(field)) {
            conflicts.push(`段 ${section} 顶层块 ${field} 同时被整块切片 ${id} 与子字段切片声明`)
          }
        }
      } else if (desc.mode === 'block-fields') {
        const wholeOwner = fieldOwners.get(desc.block)
        if (wholeOwner) {
          conflicts.push(`段 ${section} 顶层块 ${desc.block} 同时被整块切片 ${wholeOwner} 与子字段切片 ${id} 声明`)
        }
        const subMap = blockFieldOwners.get(desc.block) ?? new Map<string, string>()
        blockFieldOwners.set(desc.block, subMap)
        for (const field of desc.fields) {
          const prev = subMap.get(field)
          if (prev) {
            conflicts.push(`段 ${section}.${desc.block}.${field} 同时归属 ${prev} 与 ${id}`)
          } else {
            subMap.set(field, id)
          }
        }
      }
    }
  }

  return { ok: conflicts.length === 0, conflicts }
}

/**
 * 把 `draft` 中属于 `sliceId` 的字段合并进 `latest`，返回新对象（不原地改入参）。
 *
 *   - `whole`：返回 `draft` 的浅拷贝；
 *   - `fields`：只覆盖本切片声明的顶层键（`undefined` 跳过）；
 *   - `block-fields`：只覆盖本切片声明的 `block` 下指定字段（`undefined` 跳过）。
 */
export function mergeSliceIntoSection<Id extends RuntimeSliceId>(
  sliceId: Id,
  latest: SliceSectionData<Id>,
  draft: SliceSectionData<Id>,
): SliceSectionData<Id> {
  const desc: RuntimeSliceDescriptor = RUNTIME_CONFIG_SLICES[sliceId]
  if (desc.mode === 'whole') {
    return { ...draft }
  }

  const latestRecord = latest as unknown as Record<string, unknown>
  const draftRecord = draft as unknown as Record<string, unknown>
  const merged: Record<string, unknown> = { ...latestRecord }

  if (desc.mode === 'fields') {
    for (const field of desc.fields) {
      const value = draftRecord[field]
      if (value === undefined) continue
      merged[field] = value
    }
    return merged as unknown as SliceSectionData<Id>
  }

  const draftBlock = draftRecord[desc.block] as Record<string, unknown> | undefined
  if (draftBlock === undefined) {
    return merged as unknown as SliceSectionData<Id>
  }
  const latestBlock = latestRecord[desc.block] as Record<string, unknown> | undefined
  const nextBlock: Record<string, unknown> = { ...(latestBlock ?? {}) }
  for (const field of desc.fields) {
    const value = draftBlock[field]
    if (value === undefined) continue
    nextBlock[field] = value
  }
  merged[desc.block] = nextBlock
  return merged as unknown as SliceSectionData<Id>
}

/**
 * 构造 `PUT /site/content_filter` 的完整 5 字段请求体（缺键兜底，绝不带只读派生字段）。
 */
function buildContentFilterWritePayload(
  merged: ContentFilterRuntimeConfig,
): ContentFilterRuntimeConfigPayload {
  return {
    words: merged.words ?? [],
    retain_days: merged.retain_days ?? 90,
    whitelist: merged.whitelist ?? [],
    whitelist_phrases: merged.whitelist_phrases ?? [],
    auto_dispose: normalizeAutoDispose(merged.auto_dispose),
  }
}

/** 通过传输端口读取指定切片对应的配置段。 */
export async function loadRuntimeSlice<Id extends RuntimeSliceId>(
  transport: RuntimeConfigTransport,
  sliceId: Id,
): Promise<SliceSectionData<Id>> {
  const desc: RuntimeSliceDescriptor = RUNTIME_CONFIG_SLICES[sliceId]
  const options = desc.timeoutMs ? { timeoutMs: desc.timeoutMs } : undefined
  const raw = await transport.readSection(desc.section, options)
  return raw as SliceSectionData<Id>
}

/**
 * 通过传输端口执行切片保存（含读-改-写与回读/响应回填）。
 *
 * 返回最新的段快照（若该切片开启 `resync: 'response'` 或 `'reread'`），否则返回本次写入后的快照。
 */
export async function saveRuntimeSlice<Id extends RuntimeSliceId>(
  transport: RuntimeConfigTransport,
  sliceId: Id,
  draft: SliceSectionData<Id>,
): Promise<SliceSectionData<Id>> {
  const desc: RuntimeSliceDescriptor = RUNTIME_CONFIG_SLICES[sliceId]
  const options = desc.timeoutMs ? { timeoutMs: desc.timeoutMs } : undefined
  const endpoint: RuntimeSliceWriteEndpoint = desc.writeEndpoint ?? 'section'

  if (endpoint === 'article-review-article') {
    const latest = (await transport.readSection('site')) as SiteRuntimeConfig
    const merged = mergeSliceIntoSection(
      'site.article.review',
      latest,
      draft as SiteRuntimeConfig,
    )
    const snapshot = await transport.updateArticleReview({ article: merged.article })
    return snapshot as SliceSectionData<Id>
  }

  if (endpoint === 'article-review-auto-dispose') {
    const cfDraft = draft as ContentFilterRuntimeConfig
    const normalized = normalizeAutoDispose(cfDraft.auto_dispose)
    await transport.updateArticleReview({
      content_filter: { auto_dispose: normalized },
    })
    return { ...cfDraft, auto_dispose: normalized } as SliceSectionData<Id>
  }

  let nextSection: SliceSectionData<Id>
  if (desc.mode === 'whole') {
    nextSection = mergeSliceIntoSection(sliceId, draft, draft)
  } else {
    const latest = (await transport.readSection(desc.section, options)) as SliceSectionData<Id>
    nextSection = mergeSliceIntoSection(sliceId, latest, draft)
  }

  const writePayload =
    desc.section === 'content_filter'
      ? buildContentFilterWritePayload(nextSection as ContentFilterRuntimeConfig)
      : nextSection

  await transport.writeSection(
    desc.section,
    writePayload as RuntimeSectionWriteMap[typeof desc.section],
    options,
  )

  if (desc.resync === 'reread') {
    const fresh = await transport.readSection(desc.section, options)
    return fresh as SliceSectionData<Id>
  }

  return nextSection
}

/**
 * 统一错误文案格式化（所有设置页共用）：
 *   - 后端业务错误（校验失败 / 越界等）：原样展示 `error.message`；
 *   - 超时错误：原样展示超时提示；
 *   - 其它 `Error`：附带原因；
 *   - 未知错误：退回 `fallback`。
 */
export function formatRuntimeConfigError(error: unknown, fallback = '保存失败'): string {
  if (isApiBusinessError(error) && error.message.trim()) {
    return error.message
  }
  if (isApiTimeoutError(error) && error.message.trim()) {
    return error.message
  }
  if (error instanceof Error && error.message.trim()) {
    return `${fallback}：${error.message}`
  }
  return fallback
}
