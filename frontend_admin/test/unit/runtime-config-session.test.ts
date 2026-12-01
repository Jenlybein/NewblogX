import { describe, expect, it } from 'vitest'

import { ApiBusinessError, ApiTimeoutError } from '~/services/http/errors'
import type { ContentFilterWord } from '~/types/api'
import { countTagChanges, countWordTableChanges } from '~/utils/contentFilterDiff'
import {
  CONTENT_FILTER_TIMEOUT_MS,
  DEFAULT_AUTO_DISPOSE,
  RUNTIME_CONFIG_SLICES,
  assertDisjointOwnership,
  formatRuntimeConfigError,
  loadRuntimeSlice,
  mergeSliceIntoSection,
  normalizeAutoDispose,
  normalizeCommentHitDisposition,
  normalizeHitDisposition,
  normalizeWatchHitDisposition,
  saveRuntimeSlice,
  type RuntimeSliceDescriptor,
} from '~/utils/runtimeConfigOwnership'
import {
  createMemoryRuntimeConfigTransport,
  defaultAiFixture,
  defaultContentFilterFixture,
  defaultSiteFixture,
} from '../helpers/memoryRuntimeConfigTransport'

describe('RUNTIME_CONFIG_SLICES 归属表互斥校验', () => {
  it('正式归属表中同段切片两两互斥', () => {
    expect(assertDisjointOwnership(RUNTIME_CONFIG_SLICES)).toEqual({
      ok: true,
      conflicts: [],
    })
  })

  it('能检出整段与字段切片共存、顶层字段重叠、整块与子字段冲突、块内子字段重叠', () => {
    const wholeConflict: Record<string, RuntimeSliceDescriptor> = {
      a: { section: 'mail', mode: 'whole' },
      b: { section: 'mail', mode: 'fields', fields: ['email_login'] },
    }
    expect(assertDisjointOwnership(wholeConflict).ok).toBe(false)

    const fieldConflict: Record<string, RuntimeSliceDescriptor> = {
      a: { section: 'ai', mode: 'fields', fields: ['enable', 'nickname'] },
      b: { section: 'ai', mode: 'fields', fields: ['nickname'] },
    }
    expect(assertDisjointOwnership(fieldConflict).conflicts).toHaveLength(1)

    const blockVsFieldConflict: Record<string, RuntimeSliceDescriptor> = {
      a: { section: 'site', mode: 'fields', fields: ['article'] },
      b: { section: 'site', mode: 'block-fields', block: 'article', fields: ['skip_examining'] },
    }
    expect(assertDisjointOwnership(blockVsFieldConflict).conflicts).toHaveLength(1)

    const fieldAfterBlockConflict: Record<string, RuntimeSliceDescriptor> = {
      a: { section: 'site', mode: 'block-fields', block: 'article', fields: ['skip_examining'] },
      b: { section: 'site', mode: 'fields', fields: ['article'] },
    }
    expect(assertDisjointOwnership(fieldAfterBlockConflict).conflicts).toHaveLength(1)

    const subFieldConflict: Record<string, RuntimeSliceDescriptor> = {
      a: { section: 'site', mode: 'block-fields', block: 'article', fields: ['skip_examining'] },
      b: { section: 'site', mode: 'block-fields', block: 'article', fields: ['skip_examining'] },
    }
    expect(assertDisjointOwnership(subFieldConflict).conflicts).toHaveLength(1)
  })
})

describe('命中处置归一化（ADR-0037）', () => {
  it('旧值 mask 与空值统一归一化为 release，评论 draft 归一化为 reject', () => {
    expect(normalizeHitDisposition('mask')).toBe('release')
    expect(normalizeHitDisposition(undefined)).toBe('release')
    expect(normalizeHitDisposition('draft')).toBe('draft')
    expect(normalizeHitDisposition('reject')).toBe('reject')

    expect(normalizeWatchHitDisposition('mask')).toBe('release')
    expect(normalizeWatchHitDisposition('reject')).toBe('release')
    expect(normalizeWatchHitDisposition('draft')).toBe('draft')

    expect(normalizeCommentHitDisposition('mask')).toBe('release')
    expect(normalizeCommentHitDisposition('draft')).toBe('reject')
    expect(normalizeCommentHitDisposition('reject')).toBe('reject')
    expect(normalizeCommentHitDisposition(null)).toBe('release')

    expect(normalizeAutoDispose(undefined)).toEqual(DEFAULT_AUTO_DISPOSE)
    expect(
      normalizeAutoDispose({ block_action: 'mask', watch_action: 'draft', comment_action: 'reject' }),
    ).toEqual({
      block_action: 'release',
      watch_action: 'draft',
      comment_action: 'reject',
    })
  })
})

describe('跨页读-改-写与线上缺陷回归', () => {
  it('回归 B1：ai 四片（basics / routing / agent / quotas）跨页读-改-写互不覆盖，且保留只读 scene_skills', async () => {
    const store = createMemoryRuntimeConfigTransport({
      ai: { ...defaultAiFixture(), enable: false, nickname: '旧名字' },
    })

    // 基础与外观页加载时拿到的旧快照
    const basicsDraft = await loadRuntimeSlice(store, 'ai.basics')
    // 期间模型与路由页新增了 fast 档位并绑定了 overwrite 场景
    const routingDraft = await loadRuntimeSlice(store, 'ai.routing')
    routingDraft.profiles = {
      ...routingDraft.profiles,
      fast: {
        label: '轻量高速',
        provider_id: '1002',
        fallback_provider_id: '1003',
        temperature: 0.3,
        effort: 'off',
      },
    }
    routingDraft.scene_routes = { overwrite: 'fast' }
    await saveRuntimeSlice(store, 'ai.routing', routingDraft)

    // 期间智能体与工具页关闭了伴读并维护了站点 FAQ
    const agentDraft = await loadRuntimeSlice(store, 'ai.agent')
    agentDraft.agent = {
      ...agentDraft.agent,
      companion_enabled: false,
      enabled_tools: ['search_articles', 'list_tags'],
      max_tool_steps: 4,
      site_faq: '投稿审核一般 24 小时内完成。',
    }
    await saveRuntimeSlice(store, 'ai.agent', agentDraft)

    // 期间额度与策略页调高了全站最大并发
    const quotasDraft = await loadRuntimeSlice(store, 'ai.quotas')
    quotasDraft.max_concurrent_runs = 32
    await saveRuntimeSlice(store, 'ai.quotas', quotasDraft)

    // 基础与外观页拿着旧快照改总闸与昵称并保存
    basicsDraft.enable = true
    basicsDraft.nickname = '新助手'
    await saveRuntimeSlice(store, 'ai.basics', basicsDraft)

    const persisted = store.snapshot('ai')
    expect(persisted.enable).toBe(true)
    expect(persisted.nickname).toBe('新助手')
    expect(persisted.profiles.fast?.provider_id).toBe('1002')
    expect(persisted.scene_routes).toEqual({ overwrite: 'fast' })
    expect(persisted.agent.companion_enabled).toBe(false)
    expect(persisted.agent.enabled_tools).toEqual(['search_articles', 'list_tags'])
    expect(persisted.agent.max_tool_steps).toBe(4)
    expect(persisted.agent.site_faq).toBe('投稿审核一般 24 小时内完成。')
    expect(persisted.max_concurrent_runs).toBe(32)
    expect(persisted.scene_skills).toEqual({ scoring: ['scoring'], moderation: ['moderation'] })
  })

  it('回归 B2：content_filter.auto_dispose 保存时完整往返 comment_action=reject 且不碰词表与白名单', async () => {
    const store = createMemoryRuntimeConfigTransport({
      content_filter: {
        ...defaultContentFilterFixture(),
        auto_dispose: {
          block_action: 'draft',
          watch_action: 'release',
          comment_action: 'reject',
        },
      },
    })

    const draft = await loadRuntimeSlice(store, 'content_filter.auto_dispose')
    expect(draft.auto_dispose.comment_action).toBe('reject')

    await saveRuntimeSlice(store, 'content_filter.auto_dispose', draft)
    const persisted = store.snapshot('content_filter')
    expect(persisted.auto_dispose).toEqual({
      block_action: 'draft',
      watch_action: 'release',
      comment_action: 'reject',
    })
    expect(persisted.words).toHaveLength(1)
    expect(persisted.whitelist).toEqual(['证书'])
  })

  it('回归 C：词表页与白名单页互不覆盖，缺 auto_dispose 时补全三键 release，读写均带 120s 超时', async () => {
    const cf = defaultContentFilterFixture()
    // 模拟老库缺少 auto_dispose
    const legacyCf = { ...cf, auto_dispose: undefined as unknown as typeof cf.auto_dispose }
    const store = createMemoryRuntimeConfigTransport({ content_filter: legacyCf })

    const wordsDraft = await loadRuntimeSlice(store, 'content_filter.words')
    // 期间白名单页新增了一条短语
    const wlDraft = await loadRuntimeSlice(store, 'content_filter.whitelist')
    wlDraft.whitelist_phrases = [...wlDraft.whitelist_phrases, 'fork 炸弹']
    await saveRuntimeSlice(store, 'content_filter.whitelist', wlDraft)

    // 词表页拿着旧快照保存词表与保留期
    wordsDraft.retain_days = 180
    wordsDraft.words = [...wordsDraft.words, { word: '办假证', tier: 'block', category: 'fake_docs' }]
    const refreshed = await saveRuntimeSlice(store, 'content_filter.words', wordsDraft)

    expect(refreshed.retain_days).toBe(180)
    expect(refreshed.whitelist_phrases).toContain('fork 炸弹')
    expect(refreshed.auto_dispose).toEqual({
      block_action: 'release',
      watch_action: 'release',
      comment_action: 'release',
    })
    const cfCalls = store.calls.filter((c) => c.section === 'content_filter')
    expect(cfCalls.length).toBeGreaterThan(0)
    expect(cfCalls.every((c) => c.timeoutMs === CONTENT_FILTER_TIMEOUT_MS)).toBe(true)
  })

  it('回归 E：site.article.review 保存走聚合端点，保留发布页字段与无 UI 块，并回填后端强制关闭的 quality_gate', async () => {
    const store = createMemoryRuntimeConfigTransport()

    // 审核规则页先加载快照
    const reviewDraft = await loadRuntimeSlice(store, 'site.article.review')
    // 期间发布页把 allow_non_admin_publish 关掉了
    const publishDraft = await loadRuntimeSlice(store, 'site.article.publish')
    publishDraft.article.allow_non_admin_publish = false
    await saveRuntimeSlice(store, 'site.article.publish', publishDraft)

    // 审核规则页关掉 score_enabled（同时 quality_gate.enabled 在前端仍为 true）
    reviewDraft.article.score_enabled = false
    reviewDraft.article.quality_gate.enabled = true
    const snapshot = await saveRuntimeSlice(store, 'site.article.review', reviewDraft)

    expect(snapshot.article.score_enabled).toBe(false)
    expect(snapshot.article.quality_gate.enabled).toBe(false)
    expect(snapshot.article.allow_non_admin_publish).toBe(false)
    expect(snapshot.about.version).toBe('1.0.0')
  })

  it('site 段块级切片（basics / login / chat）互不覆盖，undefined 字段跳过且不改入参', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const basicsDraft = await loadRuntimeSlice(store, 'site.basics')
    const chatDraft = await loadRuntimeSlice(store, 'site.chat')

    basicsDraft.site_info.beian = '沪ICP备9999号'
    await saveRuntimeSlice(store, 'site.basics', basicsDraft)

    chatDraft.chat.stranger_msg_enabled = false
    await saveRuntimeSlice(store, 'site.chat', chatDraft)

    expect(store.snapshot('site').site_info.beian).toBe('沪ICP备9999号')
    expect(store.snapshot('site').chat.stranger_msg_enabled).toBe(false)

    // mergeSliceIntoSection 边界：undefined 跳过，缺 block 起底空对象，不原地改入参
    const latest = defaultSiteFixture()
    const partialDraft = { ...defaultSiteFixture(), login: undefined as unknown as typeof latest.login }
    const mergedLogin = mergeSliceIntoSection('site.login', latest, partialDraft)
    expect(mergedLogin.login).toBe(latest.login)

    const missingArticleDraft = { ...defaultSiteFixture(), article: undefined as unknown as typeof latest.article }
    expect(mergeSliceIntoSection('site.article.publish', latest, missingArticleDraft).article).toBe(
      latest.article,
    )

    const missingLatestArticle = { ...defaultSiteFixture(), article: undefined as unknown as typeof latest.article }
    const draftWithUndef = defaultSiteFixture()
    delete (draftWithUndef.article as Partial<typeof draftWithUndef.article>).max_tags_per_article
    const mergedFromEmpty = mergeSliceIntoSection('site.article.publish', missingLatestArticle, draftWithUndef)
    expect(mergedFromEmpty.article.allow_non_admin_publish).toBe(true)
  })

  it('整段切片保存与 captcha 保存后回读', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const mailDraft = await loadRuntimeSlice(store, 'mail')
    mailDraft.from_name = 'NewName'
    await saveRuntimeSlice(store, 'mail', mailDraft)
    expect(store.snapshot('mail').from_name).toBe('NewName')

    const captchaDraft = await loadRuntimeSlice(store, 'captcha')
    captchaDraft.driver = 'math'
    const reread = await saveRuntimeSlice(store, 'captcha', captchaDraft)
    expect(reread.driver).toBe('math')
    expect(store.calls.filter((c) => c.section === 'captcha' && c.op === 'read')).toHaveLength(2)
  })
})

describe('统一错误格式化 formatRuntimeConfigError', () => {
  it('优先展示 ApiBusinessError 与 ApiTimeoutError 文案，其余附带原因或回退默认', () => {
    expect(formatRuntimeConfigError(new ApiBusinessError('图片宽度需在 80–400 之间', 1001))).toBe(
      '图片宽度需在 80–400 之间',
    )
    const timeoutErr = new ApiTimeoutError('/site/mail', 15000)
    expect(formatRuntimeConfigError(timeoutErr)).toBe(timeoutErr.message)
    expect(formatRuntimeConfigError(new Error('network down'), '保存失败')).toBe(
      '保存失败：network down',
    )
    expect(formatRuntimeConfigError(new Error('   '), '保存失败')).toBe('保存失败')
    expect(formatRuntimeConfigError('unknown', '保存失败')).toBe('保存失败')
  })
})

describe('内容过滤脏标记计数（contentFilterDiff）', () => {
  it('统计词表新增、删除、改档位/类目（同词改两项只算一条）', () => {
    const base: ContentFilterWord[] = [
      { word: '代开发票', tier: 'block', category: 'fake_docs' },
      { word: '加微信', tier: 'watch', category: 'fraud' },
    ]
    const next: ContentFilterWord[] = [
      { word: '代开发票', tier: 'watch', category: 'fraud' }, // 改两项 → 1
      { word: '新词', tier: 'block', category: 'drugs' }, // 新增 → 1；加微信删除 → 1
    ]
    expect(countWordTableChanges(base, next)).toBe(3)
    expect(countWordTableChanges(base, base)).toBe(0)
  })

  it('统计白名单新增与删除（大小写不敏感、缺基线不炸）', () => {
    expect(countTagChanges(undefined, ['SSL'])).toBe(1)
    expect(countTagChanges(['SSL', '证书'], ['ssl', '验证码'])).toBe(2)
    expect(countTagChanges(['SSL'], ['ssl'])).toBe(0)
  })
})
