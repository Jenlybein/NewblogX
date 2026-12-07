import { createApp, defineComponent, h, inject, provide, type App, type Component, type InjectionKey } from 'vue'

export type StubMap = Record<string, unknown>

export function createPassthroughStub(name: string, tag: 'div' | 'span' = 'div') {
  return defineComponent({
    name,
    inheritAttrs: false,
    setup(_, { slots, attrs }) {
      return () =>
        h(tag, { ...attrs, 'data-stub': name }, [
          slots.header ? h('div', { 'data-slot': 'header' }, slots.header()) : null,
          slots['header-extra'] ? h('div', { 'data-slot': 'header-extra' }, slots['header-extra']()) : null,
          slots.default?.() ?? null,
          slots.footer ? h('div', { 'data-slot': 'footer' }, slots.footer()) : null,
        ])
    },
  })
}

export function createAdminInfoTipStub() {
  return {
    default: defineComponent({
      name: 'AdminInfoTip',
      props: { text: { type: String, default: '' } },
      setup: (props) => () => h('span', { 'data-role': 'admin-info-tip', 'data-text': props.text }),
    }),
  }
}

function makeInputStub(tag: 'auto' | 'input' | 'textarea' = 'auto') {
  return defineComponent({
    name: 'NInput',
    inheritAttrs: false,
    props: { value: { type: String, default: '' }, disabled: Boolean },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        h(tag === 'auto' ? (attrs.type === 'textarea' ? 'textarea' : 'input') : tag, {
          ...attrs,
          value: props.value ?? '',
          disabled: props.disabled,
          'data-stub': 'NInput',
          onInput: (e: Event) => emit('update:value', (e.target as HTMLInputElement | HTMLTextAreaElement).value),
        })
    },
  })
}

function makeInputNumberStub(defaultValue = 0) {
  return defineComponent({
    name: 'NInputNumber',
    inheritAttrs: false,
    props: { value: { type: Number, default: defaultValue }, disabled: Boolean },
    emits: ['update:value'],
    setup(props, { emit, slots, attrs }) {
      return () => {
        const inputEl = h('input', {
          ...attrs,
          type: 'number',
          value: props.value ?? defaultValue,
          disabled: props.disabled,
          'data-stub': 'NInputNumber',
          onInput: (e: Event) => emit('update:value', Number((e.target as HTMLInputElement).value)),
        })
        return slots.suffix
          ? h('div', { 'data-stub': 'NInputNumberWrap' }, [inputEl, h('span', { 'data-role': 'input-number-suffix' }, slots.suffix())])
          : inputEl
      }
    },
  })
}

function makeSelectStub(selectNumeric = false) {
  return defineComponent({
    name: 'NSelect',
    inheritAttrs: false,
    props: { value: { type: [Number, String, Object], default: '' }, options: { type: Array, default: () => [] }, disabled: Boolean },
    emits: ['update:value'],
    setup(props, { emit, attrs }) {
      return () =>
        h(
          'select',
          {
            ...attrs,
            value: props.value ?? '',
            disabled: props.disabled,
            'data-stub': 'NSelect',
            onChange: (e: Event) => {
              const raw = (e.target as HTMLSelectElement).value
              emit('update:value', selectNumeric ? (raw === '' ? null : Number.isNaN(Number(raw)) ? raw : Number(raw)) : raw)
            },
          },
          [
            ...(selectNumeric ? [h('option', { value: '' }, '全部')] : []),
            ...(props.options as Array<{ label: string; value: string | number }>).map((opt) =>
              h('option', { value: String(opt.value), selected: opt.value === props.value }, opt.label),
            ),
          ],
        )
    },
  })
}

function makeModalStub(role?: string) {
  return defineComponent({
    name: 'NModal',
    inheritAttrs: false,
    props: { show: Boolean, title: { type: String, default: '' } },
    emits: ['update:show'],
    setup(props, { slots, attrs }) {
      return () =>
        props.show
          ? h('div', { ...attrs, 'data-stub': 'NModal', 'data-modal-title': props.title, ...(role ? { 'data-role': role } : {}) }, [
              slots.default?.() ?? null,
              slots.footer?.() ?? null,
            ])
          : null
    },
  })
}

function makeButtonStub(emitClick: boolean) {
  return defineComponent({
    name: 'NButton',
    inheritAttrs: false,
    props: { loading: Boolean, disabled: Boolean, type: { type: String, default: 'default' } },
    emits: emitClick ? ['click'] : [],
    setup(props, { slots, attrs, emit }) {
      return () =>
        h(
          'button',
          {
            type: 'button',
            disabled: props.disabled,
            'data-loading': String(Boolean(props.loading)),
            ...attrs,
            'data-stub': 'NButton',
            'data-type': props.type,
            ...(emitClick ? { onClick: () => emit('click') } : {}),
          },
          slots.default?.() ?? [],
        )
    },
  })
}

export function createSettingsNaiveStubs(options: { messageMock?: unknown; overrides?: StubMap } = {}): StubMap {
  const { messageMock, overrides = {} } = options
  const checkboxGroupKey = Symbol('NCheckboxGroup')
  const NRadioButton = defineComponent({
    name: 'NRadioButton',
    inheritAttrs: false,
    props: { value: { type: String, default: '' } },
    setup: (props, { slots, attrs }) => () =>
      h('button', { type: 'button', ...attrs, 'data-stub': 'NRadioButton', 'data-radio-value': props.value }, slots.default?.() ?? []),
  })

  return {
    NAlert: defineComponent({
      name: 'NAlert',
      inheritAttrs: false,
      props: { type: { type: String, default: 'default' } },
      setup: (props, { slots, attrs }) => () =>
        h('div', { ...attrs, 'data-stub': 'NAlert', 'data-alert-type': props.type }, slots.default?.() ?? []),
    }),
    NButton: makeButtonStub(false),
    NCard: defineComponent({
      name: 'NCard',
      inheritAttrs: false,
      props: { title: { type: String, default: '' } },
      setup: (props, { slots, attrs }) => () =>
        h('section', { ...attrs, 'data-stub': 'NCard', 'data-card-title': props.title }, [
          h('header', { 'data-card-slot': 'header', 'data-slot': 'header' }, [
            slots.header ? slots.header() : props.title ? h('span', props.title) : null,
            slots['header-extra'] ? h('div', { 'data-card-slot': 'header-extra', 'data-slot': 'header-extra' }, slots['header-extra']()) : null,
          ]),
          h('div', { 'data-card-slot': 'body' }, slots.default?.() ?? []),
          slots.footer ? h('div', { 'data-slot': 'footer' }, slots.footer()) : null,
        ]),
    }),
    NCheckboxGroup: defineComponent({
      name: 'NCheckboxGroup',
      inheritAttrs: false,
      props: { value: { type: Array, default: () => [] } },
      emits: ['update:value'],
      setup(props, { slots, emit, attrs }) {
        const toggle = (item: string, checked: boolean) => {
          const cur = (props.value as string[]).map(String)
          emit('update:value', checked ? Array.from(new Set([...cur, item])) : cur.filter((v) => v !== item))
        }
        provide(checkboxGroupKey, { toggle, isChecked: (item: string) => (props.value as string[]).map(String).includes(item) })
        return () => h('div', { ...attrs, 'data-stub': 'NCheckboxGroup' }, slots.default?.() ?? [])
      },
    }),
    NCheckbox: defineComponent({
      name: 'NCheckbox',
      inheritAttrs: false,
      props: { value: { type: String, default: '' } },
      setup(props, { slots, attrs }) {
        const group = inject<{ toggle: (item: string, checked: boolean) => void; isChecked: (item: string) => boolean } | null>(checkboxGroupKey, null)
        return () =>
          h('label', { 'data-stub': 'NCheckboxLabel' }, [
            h('input', {
              ...attrs,
              type: 'checkbox',
              value: props.value,
              checked: group ? group.isChecked(props.value) : false,
              'data-stub': 'NCheckbox',
              onChange: (e: Event) => group?.toggle(props.value, (e.target as HTMLInputElement).checked),
            }),
            ...(slots.default?.() ?? []),
          ])
      },
    }),
    NDataTable: defineComponent({
      name: 'NDataTable',
      inheritAttrs: false,
      props: { columns: { type: Array, default: () => [] }, data: { type: Array, default: () => [] }, scrollX: { type: [Number, String], default: undefined } },
      setup: (props, { attrs }) => () =>
        h('div', { ...attrs, 'data-stub': 'NDataTable', 'data-scroll-x': props.scrollX === undefined ? '' : String(props.scrollX), 'data-row-count': String(props.data.length) }),
    }),
    NDivider: createPassthroughStub('NDivider'),
    NDynamicTags: createPassthroughStub('NDynamicTags'),
    NForm: createPassthroughStub('NForm'),
    NFormItem: defineComponent({
      name: 'NFormItem',
      inheritAttrs: false,
      props: { label: { type: String, default: '' }, feedback: { type: String, default: '' } },
      setup: (props, { slots, attrs }) => () =>
        h('div', { ...attrs, 'data-stub': 'NFormItem', 'data-label': props.label }, [
          slots.label ? h('div', { 'data-slot': 'label', 'data-role': 'form-item-label' }, slots.label()) : h('span', { 'data-role': 'form-item-label' }, props.label),
          slots.default?.() ?? null,
          slots.feedback ? h('div', { 'data-role': 'form-item-feedback' }, slots.feedback()) : props.feedback ? h('div', { 'data-role': 'form-item-feedback' }, props.feedback) : null,
        ]),
    }),
    NInput: makeInputStub('auto'),
    NInputNumber: makeInputNumberStub(0),
    NModal: makeModalStub(),
    NPopconfirm: defineComponent({
      name: 'NPopconfirm',
      inheritAttrs: false,
      emits: ['positive-click'],
      setup: (_, { slots, emit }) => () =>
        h('div', { 'data-stub': 'NPopconfirm' }, [
          slots.trigger?.() ?? null,
          h('div', { 'data-stub': 'NPopconfirmContent' }, slots.default?.() ?? []),
          h('button', { type: 'button', 'data-stub': 'NPopconfirmConfirm', onClick: () => emit('positive-click') }, '确认'),
        ]),
    }),
    NPopover: defineComponent({
      name: 'NPopover',
      inheritAttrs: false,
      props: { show: Boolean },
      setup: (props, { slots, attrs }) => () =>
        h('span', { ...attrs, 'data-stub': 'NPopover', 'data-open': String(props.show) }, [
          slots.trigger?.() ?? null,
          h('div', { 'data-stub': 'NPopoverContent', 'data-open': props.show ? 'true' : 'false' }, slots.default?.() ?? []),
        ]),
    }),
    NRadio: NRadioButton,
    NRadioButton,
    NRadioGroup: defineComponent({
      name: 'NRadioGroup',
      inheritAttrs: false,
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup: (props, { slots, emit, attrs }) => () =>
        h('div', {
          ...attrs,
          'data-stub': 'NRadioGroup',
          'data-value': props.value,
          onClick: (e: Event) => {
            const target = (e.target as HTMLElement).closest('[data-radio-value]') as HTMLElement | null
            if (target?.dataset.radioValue) emit('update:value', target.dataset.radioValue)
          },
        }, slots.default?.() ?? []),
    }),
    NSelect: makeSelectStub(false),
    NSlider: defineComponent({
      name: 'NSlider',
      inheritAttrs: false,
      props: { value: { type: Number, default: 0 } },
      emits: ['update:value'],
      setup: (props, { emit, attrs }) => () =>
        h('input', { ...attrs, type: 'range', value: props.value ?? 0, 'data-stub': 'NSlider', onInput: (e: Event) => emit('update:value', Number((e.target as HTMLInputElement).value)) }),
    }),
    NSpace: createPassthroughStub('NSpace'),
    NSwitch: defineComponent({
      name: 'NSwitch',
      inheritAttrs: false,
      props: { value: Boolean, disabled: Boolean },
      emits: ['update:value'],
      setup: (props, { emit, attrs }) => () =>
        h('input', { ...attrs, type: 'checkbox', checked: props.value, disabled: props.disabled, 'data-stub': 'NSwitch', onChange: (e: Event) => emit('update:value', (e.target as HTMLInputElement).checked) }),
    }),
    NTag: createPassthroughStub('NTag'),
    ...(messageMock ? { useMessage: () => messageMock } : {}),
    ...overrides,
  }
}

export function createRuntimeSettingHarness<T>(
  transportKey: InjectionKey<T>,
  waitFor: (fn: () => void) => Promise<void>,
  options: { withNuxtLink?: boolean } = {},
) {
  const mounted: Array<{ app: App<Element>; host: HTMLElement }> = []
  return {
    track(app: App<Element>, host: HTMLElement) {
      mounted.push({ app, host })
    },
    async mountWithStore(component: Component, store: T, readySelector = '[data-stub="NForm"]') {
      const host = document.createElement('div')
      document.body.appendChild(host)
      const app = createApp(component)
      if (options.withNuxtLink) {
        app.component('NuxtLink', defineComponent({
          name: 'NuxtLink',
          props: { to: { type: [String, Object], default: '' } },
          setup: (props, { slots }) => () => h('a', { href: typeof props.to === 'string' ? props.to : '' }, slots.default?.() ?? []),
        }))
      }
      app.provide(transportKey, store)
      app.mount(host)
      mounted.push({ app, host })
      await waitFor(() => { if (!host.querySelector(readySelector)) throw new Error(`waiting for ${readySelector}`) })
      return host
    },
    findButton(host: HTMLElement, text: string): HTMLButtonElement {
      const btn = [...host.querySelectorAll('button')].find((el) => el.textContent?.includes(text))
      if (!btn) throw new Error(`未找到按钮「${text}」`)
      return btn
    },
    unmountAll() {
      for (const { app, host } of mounted.splice(0)) {
        app.unmount()
        host.remove()
      }
    },
  }
}

export interface AdminPageNaiveStubOptions {
  messageMock?: unknown
  dialogMock?: unknown
  cardRole?: string
  table?: {
    role: string
    rowRole: string | ((row: Record<string, unknown>) => string)
    includeColTitles?: boolean
    includeColKeys?: boolean
    includeFirstCol?: boolean
    selectableRowKey?: string
  }
  drawerRole?: string
  drawerDetailedContent?: boolean
  modalRole?: string
  emptyRole?: string
  pagination?: { role: string; countMode: 'itemCount' | 'pageCount' }
  tabs?: { role: string; tabRolePrefix: string }
  inputTag?: 'input' | 'textarea'
  selectNumeric?: boolean
  overrides?: StubMap
}

export function createAdminPageNaiveStubs(options: AdminPageNaiveStubOptions): StubMap {
  const { messageMock, dialogMock, table, pagination, tabs, overrides = {} } = options
  const stubs: StubMap = {
    NButton: makeButtonStub(true),
    NCard: options.cardRole
      ? defineComponent({ name: 'NCard', setup: (_, { slots, attrs }) => () => h('section', { ...attrs, 'data-role': options.cardRole }, [slots.header?.(), slots.default?.()]) })
      : createPassthroughStub('NCard'),
    NCheckbox: defineComponent({
      name: 'NCheckbox',
      props: { checked: Boolean },
      emits: ['update:checked'],
      setup: (props, { emit, attrs }) => () =>
        h('input', { ...attrs, type: 'checkbox', checked: props.checked, onChange: (e: Event) => emit('update:checked', (e.target as HTMLInputElement).checked) }),
    }),
    NDatePicker: createPassthroughStub('NDatePicker'),
    NDescriptions: createPassthroughStub('NDescriptions'),
    NDescriptionsItem: createPassthroughStub('NDescriptionsItem'),
    NDrawerContent: options.drawerDetailedContent
      ? defineComponent({
          name: 'NDrawerContent',
          props: { title: { type: String, default: '' } },
          setup: (props, { slots }) => () =>
            h('div', [h('header', props.title), h('div', { 'data-role': 'drawer-body' }, slots.default?.()), h('footer', { 'data-role': 'drawer-footer' }, slots.footer?.())]),
        })
      : createPassthroughStub('NDrawerContent'),
    NEmpty: options.emptyRole
      ? defineComponent({ name: 'NEmpty', props: { description: { type: String, default: '' } }, setup: (props) => () => h('div', { 'data-role': options.emptyRole }, props.description) })
      : createPassthroughStub('NEmpty'),
    NForm: createPassthroughStub('NForm'),
    NFormItem: defineComponent({
      name: 'NFormItem',
      props: { label: { type: String, default: '' } },
      setup: (props, { slots }) => () => h('div', { 'data-form-label': props.label }, [h('label', props.label), slots.default?.()]),
    }),
    NInput: makeInputStub(options.inputTag ?? 'input'),
    NInputNumber: makeInputNumberStub(7),
    NModal: makeModalStub(options.modalRole),
    NPopconfirm: defineComponent({
      name: 'NPopconfirm',
      emits: ['positiveClick'],
      setup: (_, { slots, emit }) => () => h('span', { 'data-role': 'popconfirm', onClick: () => emit('positiveClick') }, slots.trigger?.()),
    }),
    NSelect: makeSelectStub(Boolean(options.selectNumeric)),
    NSpace: createPassthroughStub('NSpace'),
    NSpin: createPassthroughStub('NSpin'),
    NTag: defineComponent({
      name: 'NTag',
      props: { type: { type: String, default: 'default' } },
      setup: (props, { slots, attrs }) => () => h('span', { ...attrs, 'data-tag-type': props.type }, slots.default?.()),
    }),
    ...(messageMock ? { useMessage: () => messageMock } : {}),
    ...(dialogMock ? { useDialog: () => dialogMock } : {}),
  }

  if (options.drawerRole) {
    stubs.NDrawer = defineComponent({
      name: 'NDrawer',
      props: { show: Boolean },
      emits: ['update:show'],
      setup: (props, { slots }) => () => (props.show ? h('aside', { 'data-role': options.drawerRole }, slots.default?.()) : null),
    })
  }
  if (table) {
    stubs.NDataTable = defineComponent({
      name: 'NDataTable',
      props: { columns: { type: Array, default: () => [] }, data: { type: Array, default: () => [] }, scrollX: { type: Number, default: 0 }, checkedRowKeys: { type: Array, default: () => [] } },
      emits: ['update:checkedRowKeys'],
      setup: (props, { emit }) => () => {
        const cols = props.columns as Array<{ title?: string; key?: string; type?: string; render?: (r: unknown) => unknown }>
        const attrs: Record<string, string> = { 'data-role': table.role, 'data-col-count': String(cols.length), 'data-scroll-x': String(props.scrollX) }
        if (table.includeColTitles) attrs['data-col-titles'] = cols.map((c) => c.title).join(',')
        if (table.includeColKeys) attrs['data-col-keys'] = cols.map((c) => c.key || c.type).join(',')
        if (table.includeFirstCol) attrs['data-first-col'] = String(cols[0]?.title || '')
        const rows = (props.data as Record<string, unknown>[]).map((row, rowIdx) =>
          h('div', { key: rowIdx, 'data-role': typeof table.rowRole === 'function' ? table.rowRole(row) : table.rowRole },
            cols.map((col, colIdx) => (col.render ? h('div', { key: colIdx }, [col.render(row) as never]) : null))),
        )
        return h('div', attrs, table.selectableRowKey ? [h('button', { 'data-role': 'select-first-row', onClick: () => emit('update:checkedRowKeys', [table.selectableRowKey]) }, 'select'), ...rows] : rows)
      },
    })
  }
  if (pagination) {
    stubs.NPagination = defineComponent({
      name: 'NPagination',
      props: { page: { type: Number, default: 1 }, itemCount: { type: Number, default: 0 }, pageCount: { type: Number, default: 1 } },
      emits: ['update:page'],
      setup: (props, { emit }) => () =>
        h('div', { 'data-role': pagination.role, ...(pagination.countMode === 'itemCount' ? { 'data-count': String(props.itemCount) } : { 'data-page-count': String(props.pageCount) }) }, [
          h('button', { 'data-role': 'page-2', onClick: () => emit('update:page', 2) }, '2'),
        ]),
    })
  }
  if (tabs) {
    stubs.NTabs = defineComponent({
      name: 'NTabs',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { slots, emit }) {
        provide('tab-select', (v: string) => emit('update:value', v))
        return () => h('div', { 'data-role': tabs.role, 'data-value': props.value }, slots.default?.())
      },
    })
    stubs.NTab = defineComponent({
      name: 'NTab',
      props: { name: { type: String, required: true } },
      setup(props, { slots }) {
        const select = inject<(v: string) => void>('tab-select', () => {})
        return () => h('button', { 'data-role': `${tabs.tabRolePrefix}${props.name}`, onClick: () => select(props.name) }, slots.default?.())
      },
    })
  }
  return { ...stubs, ...overrides }
}
