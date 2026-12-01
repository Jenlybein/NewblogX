import type {
  AIRuntimeConfig,
  CaptchaRuntimeConfig,
  ContentFilterRuntimeConfig,
  DecoRuntimeConfig,
  LogRuntimeConfig,
  MailRuntimeConfig,
  OAuthRuntimeConfig,
  SMSRuntimeConfig,
  SiteRuntimeConfig,
  StorageRuntimeConfig,
} from '~/types/api'
import { defaultDecoConfig } from '~/utils/decoParams'
import {
  normalizeAutoDispose,
  type ArticleReviewUpdatePayload,
  type RuntimeConfigTransport,
  type RuntimeSectionDataMap,
  type RuntimeSectionName,
  type RuntimeSectionWriteMap,
} from '~/utils/runtimeConfigOwnership'

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

export function defaultSiteFixture(): SiteRuntimeConfig {
  return {
    site_info: { beian: '京ICP备0001号' },
    seo: { keywords: 'blog,tech', description: '技术博客' },
    login: {
      username_pwd_login: true,
      login_fail_window_minute: 15,
      login_fail_user_max: 5,
      login_fail_ip_max: 20,
    },
    article: {
      allow_non_admin_publish: true,
      allow_non_admin_draft: true,
      show_non_admin_articles: true,
      max_tags_per_article: 5,
      skip_examining: false,
      submit_daily_max: 15,
      score_enabled: true,
      ai_compliance_enabled: true,
      ai_failure_action: 'manual',
      quality_gate: {
        enabled: true,
        pass_score: 50,
        gray_band_width: 2,
        band_poor_max: 30,
        band_unqualified_max: 59,
        band_normal_max: 80,
        band_good_max: 89,
      },
    },
    chat: {
      stranger_msg_enabled: true,
      rate_window_sec: 10,
      rate_daily_max: 100,
    },
    about: { site_date: '2025-01-01', qq: '', version: '1.0.0', wechat: '', github: '', bilibili: '', gitee: '' },
    project: { title: 'JellyBin', icon: '', web_path: '' },
    reconcile: { interval_minutes: 30 },
  } as SiteRuntimeConfig
}

export function defaultAiFixture(): AIRuntimeConfig {
  return {
    enable: true,
    assistant_enabled: true,
    nickname: '捏捏',
    avatar: '',
    abstract: 'AI 助手',
    quick_prompts: [],
    timeout_sec: 30,
    max_input_chars: 4000,
    temperature: 0.7,
    max_concurrent_runs: 20,
    profiles: {
      default: {
        label: '默认主力',
        provider_id: '',
        fallback_provider_id: '',
        temperature: 0.7,
        effort: '',
      },
    },
    scene_routes: {},
    agent: {
      explore_enabled: true,
      companion_enabled: true,
      faq_enabled: true,
      client_actions_enabled: true,
      enabled_tools: [
        'search_articles',
        'get_article_outline',
        'search_authors',
        'get_author_articles',
        'list_collections',
        'get_collection_outline',
        'list_tags',
        'get_hot_articles',
      ],
      enabled_client_actions: [
        'bookmark_article',
        'create_draft_with_outline',
        'follow_author',
        'like_article',
        'navigate_page',
        'open_modal',
        'scroll_to_heading',
        'set_theme',
      ],
      max_tool_steps: 3,
      site_faq: '',
      dom_agent_scope: 'admin_only',
      dom_max_concurrent_runs: 5,
      dom_admin_max_steps: 8,
      dom_user_max_steps: 4,
      dom_daily_user_limit: 5,
    },
    scene_skills: { scoring: ['scoring'], moderation: ['moderation'] },
    daily_limits: {
      scoring: 20,
      metainfo: 30,
      overwrite: 30,
      diagnose: 30,
      search_rewrite: 50,
      search_answer: 50,
      moderation: 20,
      agent_chat: 50,
    },
  }
}

export function defaultContentFilterFixture(): ContentFilterRuntimeConfig {
  return {
    words: [{ word: '代开发票', tier: 'block', category: 'fake_docs' }],
    retain_days: 90,
    whitelist: ['证书'],
    whitelist_phrases: ['安全套接层'],
    auto_dispose: {
      block_action: 'release',
      watch_action: 'release',
      comment_action: 'release',
    },
    required_categories: ['politics', 'violence'],
    missing_required_categories: ['politics', 'violence'],
    whitelist_stats: { total: 2, words: 1, phrases: 1, duplicates: 0 },
  }
}

export function defaultCaptchaFixture(): CaptchaRuntimeConfig {
  return {
    captcha: true,
    captcha_login: true,
    captcha_email_verify: true,
    captcha_phone_verify: true,
    captcha_register: true,
    driver: 'string',
    width: 240,
    height: 80,
    length: 4,
    source: '23456789ABCDEFGHJKMNPQRSTUVWXYZ',
    noise_count: 10,
    show_line_hollow: false,
    show_line_slime: false,
    show_line_sine: false,
    bg_color: '#FFFFFF10',
    max_skew: 0.5,
    dot_count: 40,
    expire_seconds: 180,
    fail_message: '图形验证码错误',
  } as CaptchaRuntimeConfig
}

export function defaultMailFixture(): MailRuntimeConfig {
  return {
    email_login: true,
    email_register: false,
    secret_id: 'sid',
    secret_key: '******',
    region: 'ap-guangzhou',
    endpoint: '',
    from_address: 'noreply@example.com',
    from_name: 'JellyBin',
    template_id: 1001,
    timeout_sec: 10,
    email_code_timeout: 5,
    email_send_window_second: 60,
    email_send_per_email_max: 3,
    email_send_per_ip_max: 10,
  } as MailRuntimeConfig
}

export function defaultSmsFixture(): SMSRuntimeConfig {
  return {
    phone_login: true,
    access_key_id: 'ak',
    access_key_secret: '******',
    endpoint: '',
    sign_name: '签名',
    template_code: 'TPL_1',
    timeout_sec: 10,
    sms_code_timeout: 5,
    sms_send_window_second: 60,
    sms_send_per_phone_max: 3,
    sms_send_per_ip_max: 10,
  } as SMSRuntimeConfig
}

export function defaultOAuthFixture(): OAuthRuntimeConfig {
  return {
    qq_login: false,
    app_id: 'appid',
    app_key: '******',
    redirect: 'https://example.com/cb',
  } as OAuthRuntimeConfig
}

export function defaultStorageFixture(): StorageRuntimeConfig {
  return {
    enable: true,
    access_key: 'ak',
    secret_key: '******',
    bucket: 'blog',
    uri: 'https://cdn.example.com',
    region: 'z0',
    prefix: 'img/',
    size: 5,
    expiry: 3600,
    private: false,
    style_delimiter: '-',
    style_list: 'list',
    style_detail: 'detail',
    style_avatar: 'avatar',
    style_cover: 'cover',
    allow_exts: ['.png', '.jpg'],
  } as StorageRuntimeConfig
}

export function defaultLogFixture(): LogRuntimeConfig {
  return {
    app: 'blogx',
    dir: '/var/log',
    wal_dir: '',
    stdout_format: 'json',
    level: 'info',
    request_log_enabled: true,
    query_default_limit: 50,
    query_max_limit: 500,
    error: {
      capture_stack: true,
      capture_min_level: 'error',
      stack_max_bytes: 4096,
      cause_chain_depth: 5,
    },
    trace: {
      enabled: true,
      request_id_equals_trace_id: true,
      inherit_from_gateway: false,
      gateway_header_priority: 'X-Trace-Id',
    },
    cleanup: {
      enabled: true,
      retention_days: 30,
      run_at: '03:30',
    },
  } as LogRuntimeConfig
}

export interface MemoryRuntimeConfigStore extends RuntimeConfigTransport {
  /** 直接读取当前内存状态（用于断言持久化的最终真相）。 */
  snapshot<S extends RuntimeSectionName>(section: S): RuntimeSectionDataMap[S]
  /** 模拟并发的兄弟页直接修改了服务端某段。 */
  setSection<S extends RuntimeSectionName>(section: S, value: RuntimeSectionDataMap[S]): void
  /** 注入下一次写操作的失败错误（测试 ApiBusinessError / ApiTimeoutError 透传）。 */
  failNextWrite(error: unknown): void
  /** 注入下一次读操作的失败错误。 */
  failNextRead(error: unknown): void
  /** 记录每次调用的元数据（方法、段名、超时）。 */
  calls: Array<{ op: 'read' | 'write' | 'article-review'; section?: RuntimeSectionName; timeoutMs?: number }>
}

/**
 * 有状态内存传输层（ADR-0006 stateful fake）。
 *
 * 忠实模拟后端约束：
 *   - `PUT /site/article-review` 带 `article` 时强制执行 ADR-0037：
 *     `score_enabled === false` → 强写 `quality_gate.enabled = false`，并返回最新 `SiteRuntimeConfig`；
 *   - `PUT /site/article-review` 带 `content_filter.auto_dispose` 时只更新 `auto_dispose`，
 *     不碰 `words` / `retain_days` / `whitelist` / `whitelist_phrases`；
 *   - `PUT /site/content_filter` 重算 `whitelist_stats` 与 `missing_required_categories`。
 */
export function createMemoryRuntimeConfigTransport(
  initial: Partial<RuntimeSectionDataMap> = {},
): MemoryRuntimeConfigStore {
  const store: RuntimeSectionDataMap = {
    site: clone(initial.site ?? defaultSiteFixture()),
    ai: clone(initial.ai ?? defaultAiFixture()),
    mail: clone(initial.mail ?? defaultMailFixture()),
    storage: clone(initial.storage ?? defaultStorageFixture()),
    oauth: clone(initial.oauth ?? defaultOAuthFixture()),
    sms: clone(initial.sms ?? defaultSmsFixture()),
    log: clone(initial.log ?? defaultLogFixture()),
    deco: clone((initial.deco ?? defaultDecoConfig()) as DecoRuntimeConfig),
    image_gc: clone(initial.image_gc ?? ({} as RuntimeSectionDataMap['image_gc'])),
    content_filter: clone(initial.content_filter ?? defaultContentFilterFixture()),
    captcha: clone(initial.captcha ?? defaultCaptchaFixture()),
  }

  let nextWriteError: unknown = null
  let nextReadError: unknown = null
  const calls: MemoryRuntimeConfigStore['calls'] = []

  return {
    calls,
    snapshot<S extends RuntimeSectionName>(section: S) {
      return clone(store[section])
    },
    setSection<S extends RuntimeSectionName>(section: S, value: RuntimeSectionDataMap[S]) {
      store[section] = clone(value)
    },
    failNextWrite(error: unknown) {
      nextWriteError = error
    },
    failNextRead(error: unknown) {
      nextReadError = error
    },
    async readSection<S extends RuntimeSectionName>(section: S, options?: { timeoutMs?: number }) {
      calls.push({ op: 'read', section, timeoutMs: options?.timeoutMs })
      if (nextReadError !== null) {
        const err = nextReadError
        nextReadError = null
        throw err
      }
      return clone(store[section])
    },
    async writeSection<S extends RuntimeSectionName>(
      section: S,
      payload: RuntimeSectionWriteMap[S],
      options?: { timeoutMs?: number },
    ) {
      calls.push({ op: 'write', section, timeoutMs: options?.timeoutMs })
      if (nextWriteError !== null) {
        const err = nextWriteError
        nextWriteError = null
        throw err
      }
      if (section === 'content_filter') {
        const cfPayload = payload as ContentFilterRuntimeConfig
        const words = cfPayload.words ?? []
        const whitelist = cfPayload.whitelist ?? []
        const phrases = cfPayload.whitelist_phrases ?? []
        const presentCategories = new Set(words.map((w) => w.category))
        const required = store.content_filter.required_categories ?? ['politics', 'violence']
        store.content_filter = clone({
          words,
          retain_days: cfPayload.retain_days ?? 90,
          whitelist,
          whitelist_phrases: phrases,
          auto_dispose: normalizeAutoDispose(cfPayload.auto_dispose),
          required_categories: required,
          missing_required_categories: required.filter((c) => !presentCategories.has(c)),
          whitelist_stats: {
            total: new Set([...whitelist, ...phrases]).size,
            words: whitelist.length,
            phrases: phrases.length,
            duplicates: 0,
          },
        })
        return
      }
      store[section] = clone(payload as RuntimeSectionDataMap[S])
    },
    async updateArticleReview(payload: ArticleReviewUpdatePayload): Promise<SiteRuntimeConfig> {
      calls.push({ op: 'article-review' })
      if (nextWriteError !== null) {
        const err = nextWriteError
        nextWriteError = null
        throw err
      }
      if (payload.article) {
        const nextArticle = clone(payload.article)
        // ADR-0037：score_enabled=false 时后端强制关闭 quality_gate.enabled
        if (!nextArticle.score_enabled && nextArticle.quality_gate) {
          nextArticle.quality_gate.enabled = false
        }
        store.site = {
          ...store.site,
          article: nextArticle,
        }
      }
      if (payload.content_filter?.auto_dispose) {
        store.content_filter = {
          ...store.content_filter,
          auto_dispose: normalizeAutoDispose(payload.content_filter.auto_dispose),
        }
      }
      return clone(store.site)
    },
  }
}
