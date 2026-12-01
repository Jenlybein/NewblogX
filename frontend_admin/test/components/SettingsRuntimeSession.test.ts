import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  computed as vueComputed,
  createApp,
  defineComponent,
  h,
  nextTick,
  onMounted as vueOnMounted,
  ref as vueRef,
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
  const { defineComponent: dc, h: vh } = await import('vue')

  const passthrough = (name: string) =>
    dc({
      name,
      inheritAttrs: false,
      setup(_, { slots, attrs }) {
        return () => vh('div', { ...attrs, 'data-stub': name }, slots.default ? slots.default() : [])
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
        vh('input', {
          ...attrs,
          value: props.value ?? '',
          'data-stub': 'NInput',
          onInput: (event: Event) => {
            emit('update:value', (event.target as HTMLInputElement).value)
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

  return {
    NAlert: passthrough('NAlert'),
    NButton: buttonStub,
    NCard: passthrough('NCard'),
    NDivider: passthrough('NDivider'),
    NForm: passthrough('NForm'),
    NFormItem: dc({
      name: 'NFormItem',
      inheritAttrs: false,
      props: { label: { type: String, default: '' } },
      setup(props, { slots, attrs }) {
        return () =>
          vh('div', { ...attrs, 'data-stub': 'NFormItem', 'data-label': props.label }, [
            slots.default ? slots.default() : null,
          ])
      },
    }),
    NInput: inputStub,
    NInputNumber: inputNumberStub,
    NPopconfirm: dc({
      name: 'NPopconfirm',
      inheritAttrs: false,
      emits: ['positive-click'],
      setup(_, { slots, emit }) {
        return () =>
          vh('div', { 'data-stub': 'NPopconfirm' }, [
            slots.trigger ? slots.trigger() : null,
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
})

const { RUNTIME_CONFIG_TRANSPORT_KEY } = await import('~/composables/useRuntimeSectionEditor')
const { default: SettingsAi } = await import('~/components/settings/SettingsAi.vue')
const { default: SettingsAiModels } = await import('~/components/settings/SettingsAiModels.vue')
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
