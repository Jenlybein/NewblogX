import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  computed as vueComputed,
  createApp,
  h,
  nextTick,
  onMounted as vueOnMounted,
  ref as vueRef,
  type Component,
} from 'vue'
import {
  createMemoryRuntimeConfigTransport,
  defaultCaptchaFixture,
  defaultLogFixture,
  defaultMailFixture,
  defaultOAuthFixture,
  defaultSiteFixture,
  defaultSmsFixture,
  type MemoryRuntimeConfigStore,
} from '../helpers/memoryRuntimeConfigTransport'
import type { CaptchaRuntimeConfig, StorageRuntimeConfig } from '~/types/api'

const { messageMock, probeMock } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  probeMock: vi.fn(),
}))

vi.mock('~/services/admin', () => ({
  probeImageStyles: probeMock,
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

  const cardStub = dc({
    name: 'NCard',
    inheritAttrs: false,
    props: { title: { type: String, default: '' } },
    setup(props, { slots, attrs }) {
      return () =>
        vh('section', { ...attrs, 'data-stub': 'NCard', 'data-card-title': props.title }, [
          vh('header', { 'data-card-slot': 'header' }, [
            slots.header ? slots.header() : props.title ? vh('span', props.title) : null,
            slots['header-extra']
              ? vh('div', { 'data-card-slot': 'header-extra' }, slots['header-extra']())
              : null,
          ]),
          vh('div', { 'data-card-slot': 'body' }, slots.default ? slots.default() : []),
        ])
    },
  })

  const popoverStub = dc({
    name: 'NPopover',
    inheritAttrs: false,
    props: { show: { type: Boolean, default: false } },
    setup(props, { slots, attrs }) {
      return () =>
        vh('span', { ...attrs, 'data-stub': 'NPopover', 'data-open': String(props.show) }, [
          slots.trigger ? slots.trigger() : null,
          props.show ? vh('div', { 'data-popover-content': 'true' }, slots.default?.()) : null,
        ])
    },
  })

  const formItemStub = dc({
    name: 'NFormItem',
    inheritAttrs: false,
    props: { label: { type: String, default: '' }, feedback: { type: String, default: '' } },
    setup(props, { slots, attrs }) {
      return () =>
        vh('div', { ...attrs, 'data-stub': 'NFormItem', 'data-label': props.label }, [
          slots.label ? vh('div', { 'data-role': 'form-item-label' }, slots.label()) : vh('span', { 'data-role': 'form-item-label' }, props.label),
          slots.default ? slots.default() : null,
          slots.feedback ? vh('div', { 'data-role': 'form-item-feedback' }, slots.feedback()) : props.feedback ? vh('div', { 'data-role': 'form-item-feedback' }, props.feedback) : null,
        ])
    },
  })

  const buttonStub = dc({
    name: 'NButton',
    inheritAttrs: false,
    props: {
      loading: { type: Boolean, default: false },
      disabled: { type: Boolean, default: false },
      type: { type: String, default: 'default' },
    },
    setup(props, { slots, attrs }) {
      return () =>
        vh(
          'button',
          {
            type: 'button',
            disabled: props.disabled,
            ...attrs,
            'data-stub': 'NButton',
            'data-type': props.type,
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
    props: {
      value: { type: String, default: '' },
      disabled: { type: Boolean, default: false },
    },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh(attrs.type === 'textarea' ? 'textarea' : 'input', {
          ...attrs,
          value: props.value ?? '',
          disabled: props.disabled,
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
    props: {
      value: { type: Number, default: 0 },
      disabled: { type: Boolean, default: false },
    },
    emits: ['update:value'],
    setup(props, { emit, slots, attrs }) {
      return () =>
        vh('div', { 'data-stub': 'NInputNumberWrap' }, [
          vh('input', {
            ...attrs,
            type: 'number',
            value: props.value ?? 0,
            disabled: props.disabled,
            'data-stub': 'NInputNumber',
            onInput: (event: Event) => {
              emit('update:value', Number((event.target as HTMLInputElement).value))
            },
          }),
          slots.suffix ? vh('span', { 'data-role': 'input-number-suffix' }, slots.suffix()) : null,
        ])
    },
  })

  const selectStub = dc({
    name: 'NSelect',
    inheritAttrs: false,
    props: {
      value: { type: String, default: '' },
      options: { type: Array, default: () => [] },
      disabled: { type: Boolean, default: false },
    },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        vh(
          'select',
          {
            ...attrs,
            value: props.value,
            disabled: props.disabled,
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

  const radioGroupStub = dc({
    name: 'NRadioGroup',
    inheritAttrs: false,
    props: { value: { type: String, default: '' } },
    emits: ['update:value'],
    setup(props, { slots, emit, attrs }) {
      return () =>
        vh(
          'div',
          {
            ...attrs,
            'data-stub': 'NRadioGroup',
            'data-value': props.value,
            onClick: (event: Event) => {
              const target = (event.target as HTMLElement).closest('[data-radio-value]') as HTMLElement | null
              if (target?.dataset.radioValue) {
                emit('update:value', target.dataset.radioValue)
              }
            },
          },
          slots.default ? slots.default() : [],
        )
    },
  })

  const radioButtonStub = dc({
    name: 'NRadioButton',
    inheritAttrs: false,
    props: { value: { type: String, default: '' } },
    setup(props, { slots, attrs }) {
      return () =>
        vh(
          'button',
          { type: 'button', ...attrs, 'data-stub': 'NRadioButton', 'data-radio-value': props.value },
          slots.default ? slots.default() : [],
        )
    },
  })

  return {
    NAlert: passthrough('NAlert'),
    NButton: buttonStub,
    NCard: cardStub,
    NDataTable: passthrough('NDataTable'),
    NDivider: passthrough('NDivider'),
    NDynamicTags: passthrough('NDynamicTags'),
    NForm: passthrough('NForm'),
    NFormItem: formItemStub,
    NInput: inputStub,
    NInputNumber: inputNumberStub,
    NPopover: popoverStub,
    NRadio: radioButtonStub,
    NRadioButton: radioButtonStub,
    NRadioGroup: radioGroupStub,
    NSelect: selectStub,
    NSlider: dc({
      name: 'NSlider',
      inheritAttrs: false,
      props: { value: { type: Number, default: 0 } },
      emits: ['update:value'],
      setup(props, { emit, attrs }) {
        return () =>
          vh('input', {
            ...attrs,
            type: 'range',
            value: props.value ?? 0,
            'data-stub': 'NSlider',
            onInput: (event: Event) => emit('update:value', Number((event.target as HTMLInputElement).value)),
          })
      },
    }),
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
  h,
})

const { RUNTIME_CONFIG_TRANSPORT_KEY } = await import('~/composables/useRuntimeSectionEditor')
const { default: SettingsSiteBasics } = await import('~/components/settings/SettingsSiteBasics.vue')
const { default: SettingsSiteLogin } = await import('~/components/settings/SettingsSiteLogin.vue')
const { default: SettingsSiteChat } = await import('~/components/settings/SettingsSiteChat.vue')
const { default: SettingsOAuth } = await import('~/components/settings/SettingsOAuth.vue')
const { default: SettingsCaptcha } = await import('~/components/settings/SettingsCaptcha.vue')
const { default: SettingsMail } = await import('~/components/settings/SettingsMail.vue')
const { default: SettingsSMS } = await import('~/components/settings/SettingsSMS.vue')
const { default: SettingsStorage } = await import('~/components/settings/SettingsStorage.vue')
const { default: SettingsLog } = await import('~/components/settings/SettingsLog.vue')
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
  probeMock.mockReset()
  for (const { app, host } of mounted.splice(0)) {
    app.unmount()
    host.remove()
  }
})

describe('站点基础 / 登录 / 私信 / 第三方登录（减负重排行为）', () => {
  it('SettingsSiteBasics：移除迁移 NAlert，收束为单卡并正常保存备案与 SEO', async () => {
    const store = createMemoryRuntimeConfigTransport({ site: defaultSiteFixture() })
    const host = await mountWithStore(SettingsSiteBasics, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(1)

    const beianInput = host.querySelector('[data-label="备案号"] input') as HTMLInputElement
    beianInput.value = '沪ICP备20260001号'
    beianInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    findButton(host, '保存站点基础配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('站点基础配置已保存')
    })
    expect(store.snapshot('site').site_info.beian).toBe('沪ICP备20260001号')
    expect(store.snapshot('site').login.username_pwd_login).toBe(true)
  })

  it('SettingsSiteLogin：移除迁移 NAlert，合为单卡并将限流说明收进圆圈 i', async () => {
    const store = createMemoryRuntimeConfigTransport({ site: defaultSiteFixture() })
    const host = await mountWithStore(SettingsSiteLogin, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(1)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(1)

    const pwdSwitch = host.querySelector('input[data-stub="NSwitch"]') as HTMLInputElement
    pwdSwitch.checked = false
    pwdSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    findButton(host, '保存登录设置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('登录设置已保存')
    })
    expect(store.snapshot('site').login.username_pwd_login).toBe(false)
  })

  it('SettingsSiteChat：移除内嵌 NAlert，使用精简后缀（秒/条、条/日）与圆圈 i', async () => {
    const store = createMemoryRuntimeConfigTransport({ site: defaultSiteFixture() })
    const host = await mountWithStore(SettingsSiteChat, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(2)
    const suffixes = [...host.querySelectorAll('[data-role="input-number-suffix"]')].map((el) =>
      el.textContent?.trim(),
    )
    expect(suffixes).toEqual(['秒/条', '条/日'])

    const windowInput = host.querySelector('input[data-role="site-chat-rate-window"]') as HTMLInputElement
    windowInput.value = '86400'
    windowInput.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()

    findButton(host, '保存私信配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('私信配置已保存')
    })
    expect(store.snapshot('site').chat.rate_window_sec).toBe(86400)
  })

  it('SettingsOAuth：移除 2 条 NAlert，4 字段全收进单卡，卡头含前台未接入标签与总开关', async () => {
    const store = createMemoryRuntimeConfigTransport({ oauth: defaultOAuthFixture() })
    const host = await mountWithStore(SettingsOAuth, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    const cards = host.querySelectorAll('[data-stub="NCard"]')
    expect(cards).toHaveLength(1)

    const card = cards[0]!
    const headerExtra = card.querySelector('[data-card-slot="header-extra"]')
    expect(headerExtra?.textContent).toContain('前台未接入')
    expect(headerExtra?.querySelector('input[data-role="oauth-qq-login"]')).not.toBeNull()
    expect(card.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(1)
    // 所有 3 个凭据输入框都在这张卡片内部，没有卡片外裸露输入
    expect(card.querySelectorAll('input[data-stub="NInput"]')).toHaveLength(3)
    expect(host.querySelectorAll('input[data-stub="NInput"]')).toHaveLength(3)

    const qqSwitch = card.querySelector('input[data-role="oauth-qq-login"]') as HTMLInputElement
    qqSwitch.checked = true
    qqSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    findButton(host, '保存第三方登录配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('第三方登录配置已保存')
    })
    expect(store.snapshot('oauth').qq_login).toBe(true)
    expect(store.snapshot('oauth').app_key).toBe('******')
  })
})

function validCaptchaFixture(): CaptchaRuntimeConfig {
  return {
    ...defaultCaptchaFixture(),
    show_hollow_line: false,
    show_slime_line: false,
    show_sine_line: false,
  } as CaptchaRuntimeConfig
}

describe('图形验证码 / 邮件 / 短信（减负重排行为）', () => {
  it('SettingsCaptcha：按所选 driver 动态隐藏无关字段，消除全部「不使用此项」提示，整合为 2 张卡', async () => {
    const store = createMemoryRuntimeConfigTransport({ captcha: validCaptchaFixture() })
    const host = await mountWithStore(SettingsCaptcha, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(2)
    expect(host.textContent).not.toContain('不使用此项')
    expect(host.textContent).not.toContain('仅纯数字使用')
    expect(host.textContent).not.toContain('仅字符型使用')

    // string 驱动：有 length、source、noise、bg、干扰线；无 max_skew、dot_count
    expect(host.querySelector('[data-role="captcha-length"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-source"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-noise"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-bg"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-hollow-line"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-max-skew"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-dot-count"]')).toBeNull()

    // 切换为 math：隐藏 length、source、max_skew、dot_count；保留 noise、bg、干扰线
    ;(host.querySelector('[data-radio-value="math"]') as HTMLButtonElement).click()
    await nextTick()
    expect(host.querySelector('[data-role="captcha-length"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-source"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-noise"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-max-skew"]')).toBeNull()
    expect(host.textContent).not.toContain('不使用此项')

    // 切换为 digit：显示 length、max_skew、dot_count；隐藏 source、noise、bg、干扰线
    ;(host.querySelector('[data-radio-value="digit"]') as HTMLButtonElement).click()
    await nextTick()
    expect(host.querySelector('[data-role="captcha-length"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-max-skew"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-dot-count"]')).not.toBeNull()
    expect(host.querySelector('[data-role="captcha-source"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-noise"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-bg"]')).toBeNull()
    expect(host.querySelector('[data-role="captcha-hollow-line"]')).toBeNull()

    // 总开关关闭时禁用 4 个入口闸门
    const master = host.querySelector('input[data-role="captcha-master-switch"]') as HTMLInputElement
    master.checked = false
    master.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect((host.querySelector('input[data-role="captcha-gate-login"]') as HTMLInputElement).disabled).toBe(true)

    findButton(host, '保存图形验证码配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('图形验证码配置已保存')
    })
    expect(store.snapshot('captcha').driver).toBe('digit')
    expect(store.snapshot('captcha').captcha).toBe(false)
  })

  it('SettingsMail：删除 3 条 NAlert，重排为 3 张规范卡片且零卡片外裸露字段', async () => {
    const store = createMemoryRuntimeConfigTransport({ mail: defaultMailFixture() })
    const host = await mountWithStore(SettingsMail, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    const cards = host.querySelectorAll('[data-stub="NCard"]')
    expect(cards).toHaveLength(3)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(3)

    // 所有表单输入项都在卡片内部（无裸露字段）
    const totalFormItems = host.querySelectorAll('[data-stub="NFormItem"]').length
    const cardFormItems = [...cards].reduce(
      (sum, card) => sum + card.querySelectorAll('[data-stub="NFormItem"]').length,
      0,
    )
    expect(totalFormItems).toBe(cardFormItems)

    findButton(host, '保存邮件配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('邮件配置已保存，下一次发信即生效')
    })
    expect(store.snapshot('mail').secret_key).toBe('******')
  })

  it('SettingsSMS：删除 3 条 NAlert，重排为 2 张规范卡片，总开关位于卡头且零裸露字段', async () => {
    const store = createMemoryRuntimeConfigTransport({ sms: defaultSmsFixture() })
    const host = await mountWithStore(SettingsSMS, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    const cards = host.querySelectorAll('[data-stub="NCard"]')
    expect(cards).toHaveLength(2)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(2)

    const firstHeaderExtra = cards[0]!.querySelector('[data-card-slot="header-extra"]')
    expect(firstHeaderExtra?.querySelector('input[data-role="sms-phone-login"]')).not.toBeNull()

    const totalFormItems = host.querySelectorAll('[data-stub="NFormItem"]').length
    const cardFormItems = [...cards].reduce(
      (sum, card) => sum + card.querySelectorAll('[data-stub="NFormItem"]').length,
      0,
    )
    expect(totalFormItems).toBe(cardFormItems)

    findButton(host, '保存短信配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('短信配置已保存')
    })
    expect(store.snapshot('sms').access_key_secret).toBe('******')
  })
})

function validStorageFixture(): StorageRuntimeConfig {
  return {
    enable: true,
    access_key: 'ak',
    secret_key: '******',
    bucket: 'blog',
    uri: 'https://cdn.example.com',
    region: 'z0',
    prefix: 'myblogx',
    size: 5,
    expiry: 3600,
    callback_url: '',
    whitelist: ['.png', '.jpg'],
    image_style_cover: 'cover',
    image_style_avatar: 'avatar',
    image_style_content: 'content',
    image_style_chat: 'chat',
    style_delimiter: '-',
    download_expiry: 3600,
    private_read: false,
    audit_enabled: true,
    audit_timeout_seconds: 30,
    audit_auto_delete_block: false,
    audit_gate_enabled: true,
  } as StorageRuntimeConfig
}

describe('对象存储 / 日志配置 / 装饰（减负重排行为）', () => {
  it('SettingsStorage：重排为 3 张规范卡，移除 5 条 NAlert，关闭审核开关时禁用子项，未保存改动时在探活区提示', async () => {
    const store = createMemoryRuntimeConfigTransport({ storage: validStorageFixture() })
    probeMock.mockResolvedValue({
      object_key: 'myblogx/test.png',
      items: [{ tier: 'origin', style_name: '', status: 200, size: 1024, error: '' }],
    })
    const host = await mountWithStore(SettingsStorage, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(3)
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(4)
    expect(host.querySelector('[data-role="probe-unsaved-notice"]')).toBeNull()

    // 关闭图片审核开关 → 子控件全部禁用
    const auditSwitch = host.querySelector('input[data-role="storage-audit-enable"]') as HTMLInputElement
    expect(auditSwitch.checked).toBe(true)
    auditSwitch.checked = false
    auditSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()

    expect((host.querySelector('input[data-role="storage-audit-timeout"]') as HTMLInputElement).disabled).toBe(true)
    expect((host.querySelector('input[data-role="storage-audit-auto-delete"]') as HTMLInputElement).disabled).toBe(true)
    expect((host.querySelector('input[data-role="storage-audit-gate"]') as HTMLInputElement).disabled).toBe(true)

    // 表单已修改未保存 → 探活区展示未保存提示
    expect(host.querySelector('[data-role="probe-unsaved-notice"]')).not.toBeNull()

    // 探活按钮仍可正常调用接口
    findButton(host, '探活检测').click()
    await vi.waitFor(() => {
      expect(probeMock).toHaveBeenCalledTimes(1)
    })

    // 保存后未保存提示消失
    findButton(host, '保存存储配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalledWith('对象存储配置已保存，下一次请求即生效')
    })
    expect(host.querySelector('[data-role="probe-unsaved-notice"]')).toBeNull()
    expect(store.snapshot('storage').audit_enabled).toBe(false)
  })

  it('SettingsLog：可编辑卡置顶、模块开关放卡头且关闭时禁用子项、只读进程参数降级为紧凑等宽信息条', async () => {
    const store = createMemoryRuntimeConfigTransport({ log: defaultLogFixture() })
    const host = await mountWithStore(SettingsLog, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    // 4 个可编辑卡：运行与查询、错误日志采集、链路追踪、本地日志清理
    const cards = host.querySelectorAll('[data-stub="NCard"]')
    expect(cards).toHaveLength(4)

    // 只读进程参数渲染为紧凑信息条（非禁用 NInput）
    const strip = host.querySelector('[data-role="log-process-strip"]')
    expect(strip).not.toBeNull()
    expect(strip?.textContent).toContain('blogx')
    expect(strip?.textContent).toContain('/var/log')
    expect(strip?.textContent).toContain('json')
    expect(strip?.querySelectorAll('input[data-stub="NInput"]')).toHaveLength(0)

    // 模块开关在卡头，关闭时禁用对应子项
    const cleanupSwitch = host.querySelector('input[data-role="log-cleanup-enable"]') as HTMLInputElement
    expect(cleanupSwitch.closest('[data-card-slot="header-extra"]')).not.toBeNull()
    cleanupSwitch.checked = false
    cleanupSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect((host.querySelector('input[data-role="log-cleanup-days"]') as HTMLInputElement).disabled).toBe(true)
    expect((host.querySelector('input[data-role="log-cleanup-run-at"]') as HTMLInputElement).disabled).toBe(true)

    const traceSwitch = host.querySelector('input[data-role="log-trace-enable"]') as HTMLInputElement
    traceSwitch.checked = false
    traceSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect((host.querySelector('input[data-role="log-trace-headers"]') as HTMLInputElement).disabled).toBe(true)

    const errorSwitch = host.querySelector('input[data-role="log-error-enable"]') as HTMLInputElement
    errorSwitch.checked = false
    errorSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect((host.querySelector('select[data-role="log-error-min-level"]') as HTMLSelectElement).disabled).toBe(true)

    findButton(host, '保存日志配置').click()
    await vi.waitFor(() => {
      expect(messageMock.success).toHaveBeenCalled()
    })
    expect(store.snapshot('log').cleanup.enabled).toBe(false)
  })

  it('SettingsDeco：移除 2 条 NAlert 与 12 条常驻说明，重排为 2 张卡，关闭挂件时收起 12 个滑块', async () => {
    const store = createMemoryRuntimeConfigTransport()
    const host = await mountWithStore(SettingsDeco, store)

    expect(host.querySelectorAll('[data-stub="NAlert"]')).toHaveLength(0)
    expect(host.querySelectorAll('[data-stub="NCard"]')).toHaveLength(2)
    // 12 个参数各自的说明都收进圆圈 i，不再常驻渲染在反馈槽里
    expect(host.querySelectorAll('button.admin-info-tip').length).toBeGreaterThanOrEqual(14)
    expect(host.querySelectorAll('[data-stub="NSlider"]')).toHaveLength(12)
    expect(host.querySelectorAll('[data-role="form-item-feedback"]')).toHaveLength(0)

    // 关闭光标挂件总开关 → 12 个滑块区域自动收起
    const charmSwitch = host.querySelector('input[data-role="deco-charm-enable"]') as HTMLInputElement
    expect(charmSwitch.checked).toBe(true)
    charmSwitch.checked = false
    charmSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(host.querySelectorAll('[data-stub="NSlider"]')).toHaveLength(0)

    // 重新开启 → 12 个滑块恢复
    charmSwitch.checked = true
    charmSwitch.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(host.querySelectorAll('[data-stub="NSlider"]')).toHaveLength(12)
  })
})
