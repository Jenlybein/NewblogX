import { readFileSync } from 'node:fs'
import { join } from 'node:path'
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
import {
  createMemoryRuntimeConfigTransport,
  defaultAiFixture,
  defaultContentFilterFixture,
  defaultSiteFixture,
  type MemoryRuntimeConfigStore,
} from '../helpers/memoryRuntimeConfigTransport'

const { messageMock, adminServiceMock } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  adminServiceMock: {
    getAiProviders: vi.fn(async () => [
      { id: '1001', name: '主力 OpenAI', vendor: 'openai', model: 'gpt-4.1', enabled: true, fields: {} },
      { id: '1002', name: '高速 DeepSeek', vendor: 'deepseek', model: 'deepseek-chat', enabled: false, fields: {} },
    ]),
    getAiVendors: vi.fn(async () => [
      {
        id: 'openai',
        name: 'OpenAI',
        note: 'OpenAI API',
        fields: [{ key: 'model', label: '模型', required: true, secret: false, placeholder: 'gpt-4.1' }],
      },
      {
        id: 'deepseek',
        name: 'DeepSeek',
        note: 'DeepSeek API',
        fields: [{ key: 'model', label: '模型', required: true, secret: false, placeholder: 'deepseek-chat' }],
      },
    ]),
    createAiProvider: vi.fn(async () => ({})),
    updateAiProvider: vi.fn(async () => ({})),
    enableAiProvider: vi.fn(async () => ({})),
    removeAiProvider: vi.fn(async () => ({})),
    getContentFilterWordStats: vi.fn(async () => ({ days: 90, items: [] })),
  },
}))

vi.mock('~/services/admin', () => adminServiceMock)

vi.mock('naive-ui', async () => {
  const { defineComponent: dc, h: vh, inject: vInject, provide: vProvide } = await import('vue')

  const passthrough = (name: string) =>
    dc({
      name,
      inheritAttrs: false,
      setup(_, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': name }, [
            slots.header ? vh('div', { 'data-slot': 'header' }, slots.header()) : null,
            slots['header-extra']
              ? vh('div', { 'data-slot': 'header-extra' }, slots['header-extra']())
              : null,
            slots.default ? slots.default() : null,
            slots.footer ? vh('div', { 'data-slot': 'footer' }, slots.footer()) : null,
          ])
      },
    })

  const alertStub = dc({
    name: 'NAlert',
    inheritAttrs: false,
    props: { type: { type: String, default: 'default' } },
    setup(props, { slots, attrs }) {
      return () =>
        vh(
          'div',
          { ...attrs, 'data-stub': 'NAlert', 'data-alert-type': props.type },
          slots.default ? slots.default() : [],
        )
    },
  })

  const popoverStub = dc({
    name: 'NPopover',
    inheritAttrs: false,
    props: { show: { type: Boolean, default: false } },
    setup(props, { slots }) {
      return () =>
        vh('span', { 'data-stub': 'NPopover' }, [
          slots.trigger ? slots.trigger() : null,
          vh(
            'div',
            {
              'data-stub': 'NPopoverContent',
              'data-open': props.show ? 'true' : 'false',
            },
            slots.default ? slots.default() : [],
          ),
        ])
    },
  })

  const modalStub = dc({
    name: 'NModal',
    inheritAttrs: false,
    props: {
      show: { type: Boolean, default: false },
      title: { type: String, default: '' },
    },
    emits: ['update:show'],
    setup(props, { slots, attrs }) {
      return () =>
        props.show
          ? vh('div', { ...attrs, 'data-stub': 'NModal', 'data-modal-title': props.title }, [
              slots.default ? slots.default() : null,
              slots.footer ? slots.footer() : null,
            ])
          : null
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
            value: props.value ?? '',
            'data-stub': 'NSelect',
            onChange: (event: Event) => {
              emit('update:value', (event.target as HTMLSelectElement).value)
            },
          },
          (props.options as Array<{ label: string; value: string }>).map(opt =>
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
          : cur.filter(v => v !== item)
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
    NAlert: alertStub,
    NButton: buttonStub,
    NCard: passthrough('NCard'),
    NCheckbox: checkboxStub,
    NCheckboxGroup: checkboxGroupStub,
    NDataTable: dc({
      name: 'NDataTable',
      inheritAttrs: false,
      props: {
        columns: { type: Array, default: () => [] },
        data: { type: Array, default: () => [] },
        scrollX: { type: [Number, String], default: undefined },
      },
      setup(props, { attrs }) {
        return () =>
          vh('div', {
            ...attrs,
            'data-stub': 'NDataTable',
            'data-scroll-x': props.scrollX === undefined ? '' : String(props.scrollX),
            'data-row-count': String(props.data.length),
          })
      },
    }),
    NDivider: passthrough('NDivider'),
    NForm: passthrough('NForm'),
    NFormItem: dc({
      name: 'NFormItem',
      inheritAttrs: false,
      props: { label: { type: String, default: '' } },
      setup(props, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': 'NFormItem', 'data-label': props.label }, [
            slots.label ? vh('div', { 'data-slot': 'label' }, slots.label()) : null,
            slots.default ? slots.default() : null,
          ])
      },
    }),
    NInput: inputStub,
    NInputNumber: inputNumberStub,
    NModal: modalStub,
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
    NPopover: popoverStub,
    NSelect: selectStub,
    NSpace: passthrough('NSpace'),
    NSwitch: switchStub,
    NTag: passthrough('NTag'),
    useMessage: () => messageMock,
  }
})

Object.assign(globalThis, {
  ref: vueRef,
  computed: vueComputed,
  onMounted: vueOnMounted,
  watch: vueWatch,
  useRoute: () => ({ query: {} }),
})

const { RUNTIME_CONFIG_TRANSPORT_KEY } = await import('~/composables/useRuntimeSectionEditor')
const { default: SettingsAi } = await import('~/components/settings/SettingsAi.vue')
const { default: SettingsAiModels } = await import('~/components/settings/SettingsAiModels.vue')
const { default: AiProviderForm } = await import('~/components/settings/AiProviderForm.vue')
const { default: SettingsAiAgent } = await import('~/components/settings/SettingsAiAgent.vue')
const { default: SettingsAiQuotas } = await import('~/components/settings/SettingsAiQuotas.vue')
const { default: SettingsContentFilter } = await import('~/components/settings/SettingsContentFilter.vue')
const { default: SettingsContentFilterWhitelist } = await import(
  '~/components/settings/SettingsContentFilterWhitelist.vue'
)
const { default: SettingsSitePublish } = await import('~/components/settings/SettingsSitePublish.vue')
const { default: SettingsHitDisposition } = await import('~/components/settings/SettingsHitDisposition.vue')
const { default: SettingsArticleReview } = await import('~/components/settings/SettingsArticleReview.vue')

const mounted: Array<{ app: ReturnType<typeof createApp>; host: HTMLElement }> = []

async function mountWithStore(component: Component, store: MemoryRuntimeConfigStore) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp(component)
  app.component('NuxtLink', defineComponent({
    name: 'NuxtLink',
    props: { to: { type: [String, Object], default: '' } },
    setup(props, { slots }) {
      const href = typeof props.to === 'string' ? props.to : ''
      return () => h('a', { href }, slots.default ? slots.default() : [])
    },
  }))
  app.provide(RUNTIME_CONFIG_TRANSPORT_KEY, store)
  app.mount(host)
  mounted.push({ app, host })
  await vi.waitFor(() => {
    expect(host.querySelector('[data-stub="NForm"], .cf-toolbar, .cf-pair')).not.toBeNull()
  })
  return host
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

describe('Slice 1: SettingsAi 减负与重排', () => {
  it('移除全部 3 条静态 info 横幅，仅在总闸关闭时显示 warning，并提供快捷问句计数与头像预览', async () => {
    const store = createMemoryRuntimeConfigTransport({
      ai: {
        ...defaultAiFixture(),
        enable: false,
        avatar: 'https://cdn.example.com/ai-avatar.png',
        quick_prompts: ['第一条', '第二条'],
      },
    })
    const host = await mountWithStore(SettingsAi, store)

    expect(host.querySelectorAll('[data-alert-type="info"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-alert-type="warning"]')).toHaveLength(1)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(2)

    const avatarPreview = host.querySelector('img[data-role="ai-avatar-preview"]') as HTMLImageElement | null
    expect(avatarPreview).not.toBeNull()
    expect(avatarPreview?.getAttribute('src')).toBe('https://cdn.example.com/ai-avatar.png')

    const counter = host.querySelector('[data-role="ai-quick-prompts-count"]')
    expect(counter?.textContent?.trim()).toBe('2 / 6 条')

    const promptsTextarea = host.querySelector('textarea[data-role="ai-quick-prompts"]') as HTMLTextAreaElement
    promptsTextarea.value = '问句一\n问句二\n问句三\n\n问句四'
    promptsTextarea.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(counter?.textContent?.trim()).toBe('4 / 6 条')

    const enableSwitch = host.querySelector('input[data-role="ai-enable-switch"]') as HTMLInputElement
    enableSwitch.checked = true
    enableSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(host.querySelectorAll('[data-alert-type="warning"]')).toHaveLength(0)
  })
})

describe('Slice 2: SettingsAiModels + AiProviderList + AiProviderForm 重排', () => {
  it('采用宽容器、零 NAlert、配置池表无固定 scroll-x，且新增自定义档位通过弹窗完成', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiModels, store)

    expect(host.querySelector('.admin-settings-panel--wide')).not.toBeNull()
    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)

    const providerTable = host.querySelector('[data-stub="NDataTable"]')
    expect(providerTable).not.toBeNull()
    expect(providerTable?.getAttribute('data-scroll-x')).toBe('')
    expect(host.textContent).not.toContain('可用模型配置池')

    // 10 条场景路由全部渲染在双列网格容器中
    expect(host.querySelectorAll('[data-scene-route]')).toHaveLength(10)
    expect(host.querySelector('.ai-scene-grid')).not.toBeNull()

    // 新增自定义档位弹窗默认关闭
    expect(host.querySelector('[data-modal-title="新增自定义档位"]')).toBeNull()
    const openBtn = host.querySelector('[data-role="open-add-profile-modal"]') as HTMLButtonElement
    expect(openBtn).not.toBeNull()
    openBtn.click()
    await nextTick()

    const modal = host.querySelector('[data-modal-title="新增自定义档位"]') as HTMLElement
    expect(modal).not.toBeNull()

    const keyInput = modal.querySelector('input[data-role="new-profile-key"]') as HTMLInputElement
    keyInput.value = 'fast'
    keyInput.dispatchEvent(new Event('input', { bubbles: true }))

    const labelInput = modal.querySelector('input[data-role="new-profile-label"]') as HTMLInputElement
    labelInput.value = '轻量高速'
    labelInput.dispatchEvent(new Event('input', { bubbles: true }))

    const providerSelect = modal.querySelector('select[data-role="new-profile-provider"]') as HTMLSelectElement
    providerSelect.value = '1002'
    providerSelect.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    const submitBtn = modal.querySelector('[data-role="confirm-add-profile"]') as HTMLButtonElement
    submitBtn.click()
    await nextTick()

    expect(host.querySelector('[data-modal-title="新增自定义档位"]')).toBeNull()
    expect(host.querySelector('[data-profile-key="fast"]')).not.toBeNull()
  })

  it('AiProviderForm 新增成功提示不再使用过时的「记得点启用」文案', async () => {
    const host = document.createElement('div')
    document.body.appendChild(host)
    const show = vueRef(true)
    const app = createApp({
      setup() {
        return () =>
          h(AiProviderForm, {
            show: show.value,
            vendors: [
              {
                id: 'openai',
                name: 'OpenAI',
                note: 'OpenAI API',
                fields: [{ key: 'model', label: '模型', required: true, secret: false, placeholder: 'gpt-4.1' }],
              },
            ],
            item: null,
            'onUpdate:show': (v: boolean) => { show.value = v },
          })
      },
    })
    app.mount(host)
    mounted.push({ app, host })

    // 触发 show 变为 true 以初始化默认供应商（重新 mount 时也可直接填写模型）
    const vendorSelect = host.querySelector('select[data-stub="NSelect"]') as HTMLSelectElement
    vendorSelect.value = 'openai'
    vendorSelect.dispatchEvent(new Event('change', { bubbles: true }))
    const inputs = host.querySelectorAll('input[data-stub="NInput"]')
    const modelInput = inputs[1] as HTMLInputElement
    modelInput.value = 'gpt-4.1-mini'
    modelInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    const saveBtn = [...host.querySelectorAll('button')].find(b => b.textContent?.trim() === '保存')!
    saveBtn.click()

    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalled()
    })
    const toast = String(messageMock.success.mock.calls[0]?.[0] ?? '')
    expect(toast).not.toContain('记得点「启用」')
    expect(toast).toContain('档位')
  })
})

describe('Slice 3: SettingsAiAgent 减负与双视图白名单', () => {
  it('采用宽容器、零 NAlert、3 张卡，且白名单双视图切换与全选/清空互不干扰', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiAgent, store)

    expect(host.querySelector('.admin-settings-panel--wide')).not.toBeNull()
    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(3)

    const toolsTab = host.querySelector('[data-role="agent-whitelist-tab-tools"]') as HTMLButtonElement
    const actionsTab = host.querySelector('[data-role="agent-whitelist-tab-actions"]') as HTMLButtonElement
    expect(toolsTab?.textContent).toContain('只读工具')
    expect(toolsTab?.textContent).toContain('8/8')
    expect(actionsTab?.textContent).toContain('前端动作')
    expect(actionsTab?.textContent).toContain('8/8')

    // 切到「前端动作」视图并清空：仅清空前端动作，不影响只读工具 8/8
    actionsTab.click()
    await nextTick()

    const clearBtn = host.querySelector('[data-role="agent-whitelist-clear"]') as HTMLButtonElement
    clearBtn.click()
    await nextTick()
    expect(actionsTab.textContent).toContain('0/8')
    expect(toolsTab.textContent).toContain('8/8')

    // 点击全选：仅恢复当前「前端动作」视图
    const selectAllBtn = host.querySelector('[data-role="agent-whitelist-select-all"]') as HTMLButtonElement
    selectAllBtn.click()
    await nextTick()
    expect(actionsTab.textContent).toContain('8/8')

    // FAQ 文本框具备全宽覆盖类
    const faq = host.querySelector('textarea[data-role="agent-site-faq"]')
    expect(faq?.className).toContain('ai-agent-faq-full')
  })

  it('页面 DOM 操控权限范围与 4 项风控配额可读写往返并带圆圈 i 风险说明', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiAgent, store)

    const scopeSelect = host.querySelector('select[data-role="agent-dom-scope"]') as HTMLSelectElement
    const concInput = host.querySelector('input[data-role="agent-dom-max-concurrent"]') as HTMLInputElement
    const adminSteps = host.querySelector('input[data-role="agent-dom-admin-max-steps"]') as HTMLInputElement
    const userSteps = host.querySelector('input[data-role="agent-dom-user-max-steps"]') as HTMLInputElement
    const dailyLimit = host.querySelector('input[data-role="agent-dom-daily-user-limit"]') as HTMLInputElement

    expect(scopeSelect.value).toBe('admin_only')
    expect(concInput.value).toBe('5')
    expect(adminSteps.value).toBe('8')
    expect(userSteps.value).toBe('4')
    expect(dailyLimit.value).toBe('5')

    scopeSelect.value = 'authenticated_users'
    scopeSelect.dispatchEvent(new Event('change', { bubbles: true }))
    concInput.value = '12'
    concInput.dispatchEvent(new Event('input', { bubbles: true }))
    adminSteps.value = '10'
    adminSteps.dispatchEvent(new Event('input', { bubbles: true }))
    userSteps.value = '5'
    userSteps.dispatchEvent(new Event('input', { bubbles: true }))
    dailyLimit.value = '0'
    dailyLimit.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    const saveBtn = [...host.querySelectorAll('button')].find(b => b.textContent?.includes('保存智能体与工具配置'))!
    saveBtn.click()
    await vi.waitFor(() => {
      expect(store.snapshot('ai').agent.dom_agent_scope).toBe('authenticated_users')
    })

    const persisted = store.snapshot('ai')
    expect(persisted.agent.dom_max_concurrent_runs).toBe(12)
    expect(persisted.agent.dom_admin_max_steps).toBe(10)
    expect(persisted.agent.dom_user_max_steps).toBe(5)
    expect(persisted.agent.dom_daily_user_limit).toBe(0)
    expect(persisted.agent.dom_allowed_actions).toEqual([
      'article_write',
      'folder_manage',
      'like_favorite',
      'relation_single',
    ])

    // 切换到「页面操作能力」页签并点全选，确认 comment_post 与 direct_message 可勾选并持久化
    const domTab = host.querySelector('button[data-role="agent-whitelist-tab-dom"]') as HTMLButtonElement
    domTab.click()
    await nextTick()
    const selectAllBtn = host.querySelector('button[data-role="agent-whitelist-select-all"]') as HTMLButtonElement
    selectAllBtn.click()
    await nextTick()
    saveBtn.click()
    await vi.waitFor(() => {
      expect(store.snapshot('ai').agent.dom_allowed_actions).toContain('comment_post')
    })
    expect(store.snapshot('ai').agent.dom_allowed_actions).toHaveLength(6)
  })
})

describe('Slice 4: SettingsAiQuotas 四列网格与可折叠 Skill 绑定', () => {
  it('移除顶部 NAlert，展示 0 = 不限徽标与圆圈 i 说明，四列网格排布且 Skill 列表可折叠', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsAiQuotas, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.textContent).toContain('0 = 不限 · 管理员豁免')
    expect(host.textContent).toContain('文章评分')
    expect(host.textContent).toContain('智能体对话（agent_chat）')
    expect(host.querySelectorAll('.ai-quotas-grid')).toHaveLength(2)
    expect(host.querySelectorAll('input[data-stub="NInputNumber"]')).toHaveLength(12)

    // Skill 绑定默认折叠，点击展开后可见绑定条目
    expect(host.querySelector('[data-role="skill-bindings-list"]')).toBeNull()
    const toggleBtn = host.querySelector('[data-role="toggle-skill-bindings"]') as HTMLButtonElement
    expect(toggleBtn).not.toBeNull()
    toggleBtn.click()
    await nextTick()

    const list = host.querySelector('[data-role="skill-bindings-list"]')
    expect(list).not.toBeNull()
    expect(list?.textContent).toContain('scoring')
    expect(list?.textContent).toContain('moderation')
  })
})

describe('Slice 5: SettingsContentFilter + SettingsContentFilterWhitelist + content-filter.css', () => {
  it('关键词过滤吸顶栏瘦身为单行，筛选条移入滚动区，试测压缩为单行且命令行导入收进气泡', async () => {
    const store = createMemoryRuntimeConfigTransport({
      content_filter: {
        ...defaultContentFilterFixture(),
        words: [{ word: '代开发票', tier: 'block', category: 'fake_docs' }],
        missing_required_categories: ['politics', 'violence'],
      },
    })
    const host = await mountWithStore(SettingsContentFilter, store)

    const head = host.querySelector('.cf-head') as HTMLElement
    expect(head).not.toBeNull()
    expect(head.querySelector('.cf-head__title')).toBeNull()
    expect(head.querySelector('.cf-head__note')).toBeNull()
    expect(head.querySelector('.cf-toolbar')).toBeNull()
    expect(head.querySelector('button.admin-info-tip')).not.toBeNull()

    // 筛选工具栏位于滚动主体中
    expect(host.querySelector('.cf-toolbar')).not.toBeNull()

    // 试一段压缩为紧凑单行且实时打星
    expect(host.querySelector('.cf-sample--inline')).not.toBeNull()
    expect(host.querySelector('[data-role="content-filter-sample"]')?.textContent).toContain('****')

    // 命令行导入说明收敛为紧凑气泡触发按钮
    expect(host.querySelector('[data-role="cf-cli-recipe-trigger"]')).not.toBeNull()
  })

  it('白名单吸顶栏单行紧凑，两栏新增输入框位于顶部且空态指向下方对照', async () => {
    const store = createMemoryRuntimeConfigTransport({
      content_filter: {
        ...defaultContentFilterFixture(),
        whitelist: [],
        whitelist_phrases: [],
      },
    })
    const host = await mountWithStore(SettingsContentFilterWhitelist, store)

    const head = host.querySelector('.cf-head') as HTMLElement
    expect(head.querySelector('.cf-head__title')).toBeNull()
    expect(head.querySelector('.cf-head__note')).toBeNull()
    expect(head.querySelector('button.admin-info-tip')).not.toBeNull()

    const panels = host.querySelectorAll('.cf-pair .cf-panel')
    expect(panels).toHaveLength(2)
    for (const panel of panels) {
      expect(panel.querySelector('button.admin-info-tip')).not.toBeNull()
      const addBar = panel.querySelector('[data-role^="cf-add-"]') as HTMLElement
      const tagBox = panel.querySelector('.cf-tagbox') as HTMLElement
      expect(addBar).not.toBeNull()
      expect(tagBox).not.toBeNull()
      // 新增输入框必须在标签盒之前（顶部）
      expect(Boolean(addBar.compareDocumentPosition(tagBox) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true)
    }

    expect(host.textContent).toContain('下方对照')
    expect(host.textContent).not.toContain('右侧对照')
  })

  it('content-filter.css 在 max-width: 1024px 对齐 .admin-main 的 12px 负边距避免中屏溢出', () => {
    const css = readFileSync(join(process.cwd(), 'app/assets/css/content-filter.css'), 'utf8')
    expect(css).toMatch(/@media\s*\(max-width:\s*1024px\)[\s\S]*?\.cf-head\s*\{[\s\S]*?margin:\s*0\s+-12px/u)
  })
})

describe('Slice 6: SettingsSitePublish + SettingsHitDisposition + SettingsArticleReview 重排', () => {
  it('SettingsSitePublish 移除全部 3 条 NAlert，合为 1 张卡 + 4 行 SettingRow + 底部审核规则链接', async () => {
    const store = createMemoryRuntimeConfigTransport({ site: defaultSiteFixture() })
    const host = await mountWithStore(SettingsSitePublish, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(1)
    expect(host.querySelectorAll('.admin-setting-row')).toHaveLength(4)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(2)
    expect(host.querySelector('a[href="/site/article-review"]')).not.toBeNull()
  })

  it('SettingsHitDisposition 3 卡合为 1 张紧凑卡，3 行 SettingRow 带实时结果预览', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsHitDisposition, store)

    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(1)
    expect(host.querySelectorAll('.admin-setting-row')).toHaveLength(3)

    const blockSelect = host.querySelector('select[data-role="hit-disposition-block"]') as HTMLSelectElement
    blockSelect.value = 'reject'
    blockSelect.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(host.textContent).toContain('文章落「已拒绝」')
  })

  it('SettingsArticleReview 合并为 2 张卡，实时放行线徽标随输入联动，并展示 0-100 质量分段条', async () => {
    const store = createMemoryRuntimeConfigTransport({ site: defaultSiteFixture() })
    const host = await mountWithStore(SettingsArticleReview, store)

    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(2)

    const pill = host.querySelector('[data-role="quality-gate-publish-line"]')
    expect(pill?.textContent).toContain('52')

    const passScoreInput = host.querySelector('input[data-role="quality-gate-pass-score"]') as HTMLInputElement
    passScoreInput.value = '60'
    passScoreInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(pill?.textContent).toContain('62')

    const bandBar = host.querySelector('[data-role="quality-gate-band-bar"]')
    expect(bandBar).not.toBeNull()
    expect(bandBar?.querySelectorAll('[data-band-segment]')).toHaveLength(5)
  })
})
