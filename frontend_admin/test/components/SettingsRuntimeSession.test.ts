import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  computed as vueComputed,
  createApp,
  defineComponent,
  h,
  nextTick,
  onMounted as vueOnMounted,
  ref as vueRef,
  watch as vueWatch,
  type Component,
} from 'vue'
import { ApiBusinessError, ApiTimeoutError } from '~/services/http/errors'
import {
  createMemoryRuntimeConfigTransport,
  defaultAiFixture,
  defaultContentFilterFixture,
  defaultSiteFixture,
  type MemoryRuntimeConfigStore,
} from '../helpers/memoryRuntimeConfigTransport'

const { messageMock } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))

vi.mock('naive-ui', async () => {
  const { defineComponent: dc, h: vh, inject: vInject, provide: vProvide } = await import('vue')

  const passthrough = (name: string) =>
    dc({
      name,
      inheritAttrs: false,
      setup(_, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': name }, [
            slots.header ? slots.header() : null,
            slots['header-extra'] ? slots['header-extra']() : null,
            slots.default ? slots.default() : null,
            slots.footer ? slots.footer() : null,
          ])
      },
    })

  const buttonStub = dc({
    name: 'NButton',
    inheritAttrs: false,
    props: { loading: { type: Boolean, default: false } },
    setup(_, { slots, attrs }) {
      return () =>
        vh(
          'button',
          {
            type: 'button',
            ...attrs,
            'data-stub': 'NButton',
          },
          slots.default ? slots.default() : [],
        )
    },
  })

  const switchStub = dc({
    name: 'NSwitch',
    inheritAttrs: false,
    props: {
      value: { type: Boolean, default: false },
      disabled: { type: Boolean, default: false },
    },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh('input', {
          ...attrs,
          type: 'checkbox',
          checked: props.value,
          disabled: props.disabled,
          'data-stub': 'NSwitch',
          onChange: (event: Event) => {
            emit('update:value', (event.target as HTMLInputElement).checked)
          },
        })
    },
  })

  const inputStub = dc({
    name: 'NInput',
    inheritAttrs: false,
    props: { value: { type: String, default: '' } },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh(attrs.type === 'textarea' ? 'textarea' : 'input', {
          ...attrs,
          value: props.value ?? '',
          'data-stub': 'NInput',
          onInput: (event: Event) => {
            emit('update:value', (event.target as HTMLInputElement | HTMLTextAreaElement).value)
          },
        })
    },
  })

  const inputNumberStub = dc({
    name: 'NInputNumber',
    inheritAttrs: false,
    props: { value: { type: Number, default: 0 } },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh('input', {
          ...attrs,
          type: 'number',
          value: props.value ?? 0,
          'data-stub': 'NInputNumber',
          onInput: (event: Event) => {
            emit('update:value', Number((event.target as HTMLInputElement).value))
          },
        })
    },
  })

  const selectStub = dc({
    name: 'NSelect',
    inheritAttrs: false,
    props: {
      value: { type: String, default: '' },
      options: { type: Array, default: () => [] },
    },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh(
          'select',
          {
            ...attrs,
            value: props.value,
            'data-stub': 'NSelect',
            onChange: (event: Event) => {
              emit('update:value', (event.target as HTMLSelectElement).value)
            },
          },
          (props.options as Array<{ label: string; value: string }>).map((opt) =>
            vh('option', { value: opt.value, selected: opt.value === props.value }, opt.label),
          ),
        )
    },
  })

  const checkboxGroupKey = Symbol('NCheckboxGroup')
  const checkboxGroupStub = dc({
    name: 'NCheckboxGroup',
    inheritAttrs: false,
    props: { value: { type: Array, default: () => [] } },
    emits: ['update:value'],
    setup(props, { slots, emit, attrs }) {
      const toggle = (item: string, checked: boolean) => {
        const cur = (props.value as string[]).map(String)
        const next = checked
          ? Array.from(new Set([...cur, item]))
          : cur.filter((v) => v !== item)
        emit('update:value', next)
      }
      const isChecked = (item: string) => (props.value as string[]).map(String).includes(item)
      vProvide(checkboxGroupKey, { toggle, isChecked })
      return () => vh('div', { ...attrs, 'data-stub': 'NCheckboxGroup' }, slots.default ? slots.default() : [])
    },
  })

  const checkboxStub = dc({
    name: 'NCheckbox',
    inheritAttrs: false,
    props: { value: { type: String, default: '' } },
    setup(props, { slots, attrs }) {
      const group = vInject(checkboxGroupKey, null) as null | {
        toggle: (item: string, checked: boolean) => void
        isChecked: (item: string) => boolean
      }
      return () =>
        vh('label', { 'data-stub': 'NCheckboxLabel' }, [
          vh('input', {
            ...attrs,
            type: 'checkbox',
            value: props.value,
            checked: group ? group.isChecked(props.value) : false,
            'data-stub': 'NCheckbox',
            onChange: (event: Event) => {
              group?.toggle(props.value, (event.target as HTMLInputElement).checked)
            },
          }),
          ...(slots.default ? slots.default() : []),
        ])
    },
  })

  return {
    NAlert: passthrough('NAlert'),
    NButton: buttonStub,
    NCard: dc({
      name: 'NCard',
      inheritAttrs: false,
      setup(_, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': 'NCard' }, [
            slots.header ? slots.header() : null,
            slots['header-extra'] ? slots['header-extra']() : null,
            ...(slots.default ? slots.default() : []),
          ])
      },
    }),
    NCheckbox: checkboxStub,
    NCheckboxGroup: checkboxGroupStub,
    NDivider: passthrough('NDivider'),
    NForm: passthrough('NForm'),
    NFormItem: dc({
      name: 'NFormItem',
      inheritAttrs: false,
      props: { label: { type: String, default: '' } },
      setup(props, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': 'NFormItem', 'data-label': props.label }, [
            slots.label ? slots.label() : null,
            slots.default ? slots.default() : null,
            slots.feedback ? slots.feedback() : null,
          ])
      },
    }),
    NInput: inputStub,
    NInputNumber: inputNumberStub,
    NModal: dc({
      name: 'NModal',
      inheritAttrs: false,
      props: { show: { type: Boolean, default: false } },
      setup(props, { slots, attrs }) {
        return () =>
          props.show
            ? vh('div', { ...attrs, 'data-stub': 'NModal' }, [
                slots.default ? slots.default() : null,
                slots.footer ? slots.footer() : null,
              ])
            : null
      },
    }),
    NPopconfirm: dc({
      name: 'NPopconfirm',
      inheritAttrs: false,
      emits: ['positive-click'],
      setup(_, { slots, emit }) {
        return () =>
          vh('div', { 'data-stub': 'NPopconfirm' }, [
            slots.trigger ? slots.trigger() : null,
            vh('div', { 'data-stub': 'NPopconfirmContent' }, slots.default ? slots.default() : []),
            vh(
              'button',
              {
                type: 'button',
                'data-stub': 'NPopconfirmConfirm',
                onClick: () => emit('positive-click'),
              },
              '确认',
            ),
          ])
      },
    }),
    NPopover: dc({
      name: 'NPopover',
      inheritAttrs: false,
      props: { show: { type: Boolean, default: false } },
      setup(_, { slots, attrs }) {
        return () =>
          vh('span', { ...attrs, 'data-stub': 'NPopover' }, [
            slots.trigger ? slots.trigger() : null,
            vh('div', { 'data-stub': 'NPopoverContent' }, slots.default ? slots.default() : []),
          ])
      },
    }),
    NRadio: passthrough('NRadio'),
    NRadioButton: passthrough('NRadioButton'),
    NRadioGroup: passthrough('NRadioGroup'),
    NSelect: selectStub,
    NSlider: inputNumberStub,
    NSpace: passthrough('NSpace'),
    NSwitch: switchStub,
    NTag: passthrough('NTag'),
    useMessage: () => messageMock,
  }
})

// AiProviderList 独立于运行时配置段，在 SettingsAiModels 里以桩替换并派发模型池快照。
vi.mock('~/components/settings/AiProviderList.vue', () => ({
  default: defineComponent({
    name: 'AiProviderListStub',
    emits: ['changed'],
    setup(_, { emit }) {
      vueOnMounted(() => {
        emit('changed', [
          { id: '1001', name: '主力 OpenAI', vendor: 'openai', model: 'gpt-4.1', enabled: true, fields: {} },
          { id: '1002', name: '高速 DeepSeek', vendor: 'deepseek', model: 'deepseek-chat', enabled: false, fields: {} },
        ])
      })
      return () => h('div', { 'data-stub': 'AiProviderList' })
    },
  }),
}))

Object.assign(globalThis, {
  ref: vueRef,
  computed: vueComputed,
  onMounted: vueOnMounted,
  watch: vueWatch,
})

const { RUNTIME_CONFIG_TRANSPORT_KEY } = await import('~/composables/useRuntimeSectionEditor')
const { default: SettingsAi } = await import('~/components/settings/SettingsAi.vue')
const { default: SettingsAiModels } = await import('~/components/settings/SettingsAiModels.vue')
const { default: SettingsAiAgent } = await import('~/components/settings/SettingsAiAgent.vue')
const { default: SettingsAiQuotas } = await import('~/components/settings/SettingsAiQuotas.vue')
const { default: SettingsHitDisposition } = await import(
  '~/components/settings/SettingsHitDisposition.vue'
)
const { default: SettingsArticleReview } = await import(
  '~/components/settings/SettingsArticleReview.vue'
)
const { default: SettingsMail } = await import('~/components/settings/SettingsMail.vue')
const { default: SettingsDeco } = await import('~/components/settings/SettingsDeco.vue')

const mounted: Array<{ app: ReturnType<typeof createApp>; host: HTMLElement }> = []

async function mountWithStore(component: Component, store: MemoryRuntimeConfigStore) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp(component)
  app.provide(RUNTIME_CONFIG_TRANSPORT_KEY, store)
  app.mount(host)
  mounted.push({ app, host })
  await vi.waitFor(() => {
    expect(host.querySelector('[data-stub="NForm"]')).not.toBeNull()
  })
  return host
}

function findButton(host: HTMLElement, text: string): HTMLButtonElement {
  const btn = [...host.querySelectorAll('button')].find((el) => el.textContent?.includes(text))
  expect(btn, `未找到按钮「${text}」`).toBeDefined()
  return btn!
}

afterEach(() => {
  messageMock.success.mockReset()
  messageMock.error.mockReset()
  messageMock.warning.mockReset()
  for (const { app, host } of mounted.splice(0)) {
    app.unmount()
    host.remove()
  }
})

describe('SettingsAi 组件行为（ai.basics 切片隔离 + 错误透传）', () => {
  it('保存基础与外观配置不覆盖模型路由、额度与 scene_skills', async () => {
    const store = createMemoryRuntimeConfigTransport({
      ai: { ...defaultAiFixture(), enable: false, nickname: '旧捏捏' },
    })
    const host = await mountWithStore(SettingsAi, store)

    // 模拟模型与路由页在后台写入自定义档位与路由
    const latest = store.snapshot('ai')
    latest.scene_routes = { overwrite: 'fast' }
    latest.max_concurrent_runs = 40
    store.setSection('ai', latest)

    // 在基础与外观页开启总闸、修改昵称并保存
    const enableSwitch = host.querySelector(
      '[data-label="启用 AI 能力（服务端可调用模型）"] input[data-stub="NSwitch"]',
    ) as HTMLInputElement
    enableSwitch.checked = true
    enableSwitch.dispatchEvent(new Event('change', { bubbles: true }))

    const nicknameInput = host.querySelector(
      '[data-label="助手昵称"] input[data-stub="NInput"]',
    ) as HTMLInputElement
    nicknameInput.value = '新捏捏'
    nicknameInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    findButton(host, '保存基础与外观配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('AI 基础与外观配置已保存')
    })

    expect(store.snapshot('ai').enable).toBe(true)
    expect(store.snapshot('ai').nickname).toBe('新捏捏')
    expect(store.snapshot('ai').scene_routes).toEqual({ overwrite: 'fast' })
    expect(store.snapshot('ai').max_concurrent_runs).toBe(40)
    expect(store.snapshot('ai').scene_skills).toEqual({ scoring: ['scoring'], moderation: ['moderation'] })
  })

  it('后端校验失败时透传业务报错，不吞成裸「保存失败」', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiQuotas, store)

    store.failNextWrite(new ApiBusinessError('每日额度不能大于 9999', 1001))
    findButton(host, '保存额度与策略配置').click()

    await vi.waitFor(() => {
      expect(messageMock.error).toHaveBeenCalledWith('每日额度不能大于 9999')
    })
  })
})

describe('SettingsAiModels 组件行为（三层模型路由管理）', () => {
  it('default 档位不可删除；新增自定义档位并绑定场景后，删除该档位自动回落 default', async () => {
    const store = createMemoryRuntimeConfigTransport({
      ai: {
        ...defaultAiFixture(),
        profiles: {
          default: {
            label: '默认主力',
            provider_id: '1001',
            fallback_provider_id: '',
            temperature: 0.7,
            effort: '',
          },
          fast: {
            label: '轻量高速',
            provider_id: '1002',
            fallback_provider_id: '1001',
            temperature: 0.3,
            effort: 'off',
          },
        },
        scene_routes: { overwrite: 'fast' },
      },
    })
    const host = await mountWithStore(SettingsAiModels, store)

    const defaultCard = host.querySelector('[data-profile-key="default"]') as HTMLElement
    expect(defaultCard).not.toBeNull()
    expect(defaultCard.querySelector('[data-stub="NPopconfirm"]')).toBeNull()

    const fastCard = host.querySelector('[data-profile-key="fast"]') as HTMLElement
    expect(fastCard).not.toBeNull()
    const confirmDeleteBtn = fastCard.querySelector('[data-stub="NPopconfirmConfirm"]') as HTMLButtonElement
    confirmDeleteBtn.click()
    await nextTick()

    findButton(host, '保存模型与路由配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('模型与路由配置已保存')
    })

    const saved = store.snapshot('ai')
    expect(saved.profiles.default).toBeDefined()
    expect(saved.profiles.fast).toBeUndefined()
    expect(saved.scene_routes.overwrite).toBeUndefined()
    expect(saved.enable).toBe(true)
  })
})

describe('SettingsAiAgent 组件行为（智能体与工具）', () => {
  it('可切换能力开关、勾选/取消工具、调整最大步数与编辑 FAQ，保存时互不覆盖兄弟切片', async () => {
    const store = createMemoryRuntimeConfigTransport({
      ai: {
        ...defaultAiFixture(),
        nickname: '捏捏原名',
        max_concurrent_runs: 25,
      },
    })
    const host = await mountWithStore(SettingsAiAgent, store)

    const companionSwitch = host.querySelector(
      'input[data-agent-switch="companion_enabled"]',
    ) as HTMLInputElement
    expect(companionSwitch.checked).toBe(true)
    companionSwitch.checked = false
    companionSwitch.dispatchEvent(new Event('change', { bubbles: true }))

    const hotToolCheckbox = host.querySelector(
      'input[data-tool-checkbox="get_hot_articles"]',
    ) as HTMLInputElement
    expect(hotToolCheckbox.checked).toBe(true)
    hotToolCheckbox.checked = false
    hotToolCheckbox.dispatchEvent(new Event('change', { bubbles: true }))

    const stepsInput = host.querySelector(
      'input[data-role="agent-max-tool-steps"]',
    ) as HTMLInputElement
    stepsInput.value = '4'
    stepsInput.dispatchEvent(new Event('input', { bubbles: true }))

    const faqInput = host.querySelector(
      'textarea[data-role="agent-site-faq"]',
    ) as HTMLTextAreaElement
    faqInput.value = '投稿规范：原创技术文章审核通过即可公开展示。'
    faqInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    findButton(host, '保存智能体与工具配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('智能体与工具配置已保存')
    })

    const saved = store.snapshot('ai')
    expect(saved.agent.companion_enabled).toBe(false)
    expect(saved.agent.enabled_tools).not.toContain('get_hot_articles')
    expect(saved.agent.enabled_tools).toContain('search_articles')
    expect(saved.agent.max_tool_steps).toBe(4)
    expect(saved.agent.site_faq).toBe('投稿规范：原创技术文章审核通过即可公开展示。')
    // 兄弟切片保持原样
    expect(saved.nickname).toBe('捏捏原名')
    expect(saved.max_concurrent_runs).toBe(25)
  })

  it('SettingsAiModels 删除自定义档位确认提示显式列出受影响的绑定场景', async () => {
    const ai = defaultAiFixture()
    ai.profiles = {
      ...ai.profiles,
      fast: {
        label: '轻量高速',
        provider_id: '1002',
        fallback_provider_id: '',
        temperature: 0.3,
        effort: 'off',
      },
    }
    ai.scene_routes = {
      overwrite: 'fast',
      agent_router: 'fast',
    }
    const store = createMemoryRuntimeConfigTransport({ ai })
    const host = await mountWithStore(SettingsAiModels, store)

    const hint = host.querySelector('[data-profile-delete-hint="fast"]')
    expect(hint?.textContent).toContain('以下场景将自动回落到 default')
    expect(hint?.textContent).toContain('选区润色改写（overwrite）')
    expect(hint?.textContent).toContain('智能体意图分流（agent_router）')
  })

  it('SettingsAi 编辑 quick_prompts 按行保存且不覆写兄弟切片', async () => {
    const ai = defaultAiFixture()
    ai.quick_prompts = ['旧问句']
    ai.max_concurrent_runs = 33
    const store = createMemoryRuntimeConfigTransport({ ai })
    const host = await mountWithStore(SettingsAi, store)

    const promptInput = host.querySelector('textarea[data-role="ai-quick-prompts"]') as HTMLTextAreaElement
    expect(promptInput.value).toBe('旧问句')
    promptInput.value = '帮我找 Go 并发文章\n\n  总结站内热门笔记  '
    promptInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    findButton(host, '保存基础与外观配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('AI 基础与外观配置已保存')
    })

    const saved = store.snapshot('ai')
    expect(saved.quick_prompts).toEqual(['帮我找 Go 并发文章', '总结站内热门笔记'])
    expect(saved.max_concurrent_runs).toBe(33)
  })

  it('SettingsAiAgent 支持逐项开关前端动作白名单（enabled_client_actions）', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiAgent, store)

    const themeCb = host.querySelector(
      'input[data-client-action-checkbox="set_theme"]',
    ) as HTMLInputElement
    expect(themeCb.checked).toBe(true)
    themeCb.checked = false
    themeCb.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    findButton(host, '保存智能体与工具配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('智能体与工具配置已保存')
    })

    const saved = store.snapshot('ai')
    expect(saved.agent.enabled_client_actions).not.toContain('set_theme')
    expect(saved.agent.enabled_client_actions).toContain('navigate_page')
  })

  it('SettingsAiQuotas 提示文案同时准确说明文章评分与智能体对话（agent_chat）按动作级预扣', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiQuotas, store)
    expect(host.textContent).toContain('文章评分')
    expect(host.textContent).toContain('智能体对话（agent_chat）')
    expect(host.textContent).not.toContain('唯一例外是评分')
  })
})

describe('SettingsHitDisposition 组件行为（回归 B2）', () => {
  it('打开并直接保存时完整回填并保留已存的 comment_action=reject', async () => {
    const store = createMemoryRuntimeConfigTransport({
      content_filter: {
        ...defaultContentFilterFixture(),
        auto_dispose: {
          block_action: 'draft',
          watch_action: 'draft',
          comment_action: 'reject',
        },
      },
    })
    const host = await mountWithStore(SettingsHitDisposition, store)

    const commentSelect = host.querySelector(
      'select[data-role="hit-disposition-comment"]',
    ) as HTMLSelectElement
    expect(commentSelect.value).toBe('reject')

    findButton(host, '保存命中处理').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalled()
    })

    expect(store.snapshot('content_filter').auto_dispose).toEqual({
      block_action: 'draft',
      watch_action: 'draft',
      comment_action: 'reject',
    })
  })
})

describe('SettingsArticleReview 组件行为（回归 E）', () => {
  it('关闭质量评分保存后，用后端返回快照把界面里的质量闸门开关同步为关闭', async () => {
    const initialSite = defaultSiteFixture()
    initialSite.article.score_enabled = true
    initialSite.article.quality_gate.enabled = true
    const store = createMemoryRuntimeConfigTransport({ site: initialSite })
    const host = await mountWithStore(SettingsArticleReview, store)

    const scoreSwitch = host.querySelector(
      '[data-label="开启质量评分"] input[data-stub="NSwitch"]',
    ) as HTMLInputElement
    const gateSwitch = host.querySelector(
      '[data-label="开启质量闸门"] input[data-stub="NSwitch"]',
    ) as HTMLInputElement
    expect(scoreSwitch.checked).toBe(true)
    expect(gateSwitch.checked).toBe(true)

    scoreSwitch.checked = false
    scoreSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    findButton(host, '保存文章审核设置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('文章审核设置已保存')
    })

    // 后端强制把 quality_gate.enabled 写成 false，组件必须立即同步到表单。
    expect(gateSwitch.checked).toBe(false)
  })
})

describe('SettingsMail 错误透传（回归 D）', () => {
  it('超时错误原样提示，不吞成裸「保存失败」', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsMail, store)

    const timeout = new ApiTimeoutError('/site/mail', 15000)
    store.failNextWrite(timeout)
    findButton(host, '保存邮件配置').click()

    await vi.waitFor(() => {
      expect(messageMock.error).toHaveBeenCalledWith(timeout.message)
    })
  })
})

describe('SettingsDeco 恢复默认行为', () => {
  it('点击「恢复默认」只改本地表单，不触发保存接口', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsDeco, store)

    const writesBefore = store.calls.filter((c) => c.op === 'write').length
    findButton(host, '恢复默认').click()
    await nextTick()

    expect(store.calls.filter((c) => c.op === 'write')).toHaveLength(writesBefore)
  })
})
