import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'

import NotificationsAdminPage from '~/pages/notifications/index.vue'

const adminApi = vi.hoisted(() => ({
  getGlobalNotifications: vi.fn(),
  createGlobalNotification: vi.fn(),
  deleteGlobalNotifications: vi.fn(),
}))

const messageMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }))
const dialogMock = vi.hoisted(() => ({
  warning: vi.fn((opts: { onPositiveClick?: () => Promise<void> | void }) => opts.onPositiveClick?.()),
}))

vi.mock('~/services/admin', () => adminApi)
vi.mock('~/components/admin/AdminInfoTip.vue', () => ({
  default: defineComponent({
    name: 'AdminInfoTip',
    props: { text: { type: String, default: '' } },
    setup(props) {
      return () => h('span', { 'data-role': 'admin-info-tip', 'data-text': props.text })
    },
  }),
}))

vi.mock('naive-ui', async () => {
  const passthrough = (name: string) =>
    defineComponent({ name, setup: (_, { slots, attrs }) => () => h('div', attrs, [slots.header?.(), slots.default?.(), slots.footer?.()]) })

  return {
    NButton: defineComponent({
      name: 'NButton',
      props: { disabled: Boolean, loading: Boolean },
      emits: ['click'],
      setup(props, { slots, emit, attrs }) {
        return () => h('button', { ...attrs, disabled: props.disabled, onClick: () => emit('click') }, slots.default?.())
      },
    }),
    NCard: defineComponent({
      name: 'NCard',
      setup(_, { slots, attrs }) {
        return () => h('section', { ...attrs, 'data-role': 'admin-card-instance' }, [slots.header?.(), slots.default?.()])
      },
    }),
    NDataTable: defineComponent({
      name: 'NDataTable',
      props: {
        columns: { type: Array, default: () => [] },
        data: { type: Array, default: () => [] },
        scrollX: { type: Number, default: 0 },
      },
      setup(props) {
        return () => h('div', {
          'data-role': 'notif-table',
          'data-col-count': String(props.columns.length),
          'data-scroll-x': String(props.scrollX),
          'data-col-titles': (props.columns as { title?: string }[]).map(c => c.title).join(','),
        }, (props.data as Record<string, unknown>[]).map((row, rowIdx) =>
          h('div', { key: rowIdx, 'data-role': 'notif-row' },
            (props.columns as { render?: (r: unknown) => unknown }[]).map((col, colIdx) =>
              col.render ? h('div', { key: colIdx }, [col.render(row) as never]) : null)),
        ))
      },
    }),
    NDatePicker: passthrough('NDatePicker'),
    NDrawer: defineComponent({
      name: 'NDrawer',
      props: { show: Boolean },
      emits: ['update:show'],
      setup(props, { slots }) {
        return () => (props.show ? h('aside', { 'data-role': 'notif-drawer' }, slots.default?.()) : null)
      },
    }),
    NDrawerContent: defineComponent({
      name: 'NDrawerContent',
      props: { title: { type: String, default: '' } },
      setup(props, { slots }) {
        return () => h('div', [h('header', props.title), slots.default?.(), h('footer', slots.footer?.())])
      },
    }),
    NEmpty: defineComponent({
      name: 'NEmpty',
      props: { description: { type: String, default: '' } },
      setup(props) {
        return () => h('div', { 'data-role': 'notif-empty' }, props.description)
      },
    }),
    NForm: passthrough('NForm'),
    NFormItem: defineComponent({
      name: 'NFormItem',
      props: { label: { type: String, default: '' } },
      setup(props, { slots }) {
        return () => h('div', { 'data-form-label': props.label }, slots.default?.())
      },
    }),
    NInput: defineComponent({
      name: 'NInput',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { emit, attrs }) {
        return () => h('input', { ...attrs, value: props.value, onInput: (e: Event) => emit('update:value', (e.target as HTMLInputElement).value) })
      },
    }),
    NPagination: defineComponent({
      name: 'NPagination',
      props: { page: { type: Number, default: 1 }, pageCount: { type: Number, default: 1 } },
      emits: ['update:page'],
      setup(props, { emit }) {
        return () => h('div', { 'data-role': 'notif-pagination', 'data-page-count': String(props.pageCount) }, [
          h('button', { 'data-role': 'page-2', onClick: () => emit('update:page', 2) }, '2'),
        ])
      },
    }),
    NSelect: defineComponent({
      name: 'NSelect',
      props: { value: { type: String, default: '' }, options: { type: Array, default: () => [] } },
      emits: ['update:value'],
      setup(props, { emit, attrs }) {
        return () => h('select', {
          ...attrs,
          value: props.value,
          onChange: (e: Event) => emit('update:value', (e.target as HTMLSelectElement).value),
        }, (props.options as { label: string; value: string }[]).map(opt =>
          h('option', { value: opt.value }, opt.label),
        ))
      },
    }),
    NSpace: passthrough('NSpace'),
    NTag: defineComponent({
      name: 'NTag',
      setup(_, { slots, attrs }) {
        return () => h('span', attrs, slots.default?.())
      },
    }),
    useMessage: () => messageMock,
    useDialog: () => dialogMock,
  }
})

const sampleNotif = {
  id: 'n-1',
  title: '系统维护公告',
  content: '今晚 23:00 进行例行数据库维护，预计耗时 10 分钟。',
  icon: 'warning',
  herf: 'https://blog.example.com/notice/1',
  is_read: false,
  create_at: '2026-11-28T10:00:00Z',
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getGlobalNotifications.mockResolvedValue({ list: [sampleNotif], has_more: true })
  adminApi.createGlobalNotification.mockResolvedValue({})
  adminApi.deleteGlobalNotifications.mockResolvedValue({})
})

describe('全局通知：全宽列表 + 抽屉发布 + 图标选择器与分页', () => {
  it('取消左右分栏改为全宽单卡列表，展示摘要/链接/过期时间与分页', async () => {
    const wrapper = mount(NotificationsAdminPage)
    await flushPromises()

    expect(wrapper.findAll('[data-role="admin-card-instance"]')).toHaveLength(1)
    expect(wrapper.find('[data-role="notif-drawer"]').exists()).toBe(false)

    const table = wrapper.get('[data-role="notif-table"]')
    expect(Number(table.attributes('data-scroll-x'))).toBeLessThanOrEqual(840)
    expect(table.attributes('data-col-titles')).toContain('过期时间')
    expect(table.text()).toContain('系统维护公告')
    expect(table.text()).toContain('https://blog.example.com/notice/1')
    expect(wrapper.get('[data-role="notif-pagination"]').attributes('data-page-count')).toBe('2')
  })

  it('点击右上角「发布通知」打开 480px 抽屉，使用图标选择器提交新通知', async () => {
    const wrapper = mount(NotificationsAdminPage)
    await flushPromises()

    await wrapper.get('[data-role="notif-create-btn"]').trigger('click')
    const drawer = wrapper.get('[data-role="notif-drawer"]')

    await drawer.get('[data-role="notif-title-input"]').setValue('版本更新')
    await drawer.get('[data-role="notif-icon-select"]').setValue('system')
    await drawer.get('[data-role="notif-content-input"]').setValue('新版本已经上线，欢迎体验。')

    await drawer.get('[data-role="notif-submit-btn"]').trigger('click')
    await flushPromises()

    expect(adminApi.createGlobalNotification).toHaveBeenCalledWith(expect.objectContaining({
      title: '版本更新',
      icon: 'system',
      content: '新版本已经上线，欢迎体验。',
      user_visible_rule: 1,
    }))
  })
})
