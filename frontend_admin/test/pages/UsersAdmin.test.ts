import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'

import UsersAdminPage from '~/pages/users/index.vue'

const adminApi = vi.hoisted(() => ({
  getAdminUsers: vi.fn(),
  createAdminUser: vi.fn(),
  updateAdminUser: vi.fn(),
  unmuteAdminUser: vi.fn(),
}))

const messageMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }))
const dialogMock = vi.hoisted(() => ({
  warning: vi.fn((opts: { onPositiveClick?: () => Promise<void> | void }) => opts.onPositiveClick?.()),
  info: vi.fn((opts: { onPositiveClick?: () => Promise<void> | void }) => opts.onPositiveClick?.()),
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
vi.mock('~/components/admin/AdminAvatar.vue', () => ({
  default: defineComponent({
    name: 'AdminAvatar',
    props: { name: { type: String, default: '' } },
    setup(props) {
      return () => h('span', { 'data-role': 'avatar' }, props.name)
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
        return () => h('button', { ...attrs, disabled: props.disabled, 'data-loading': String(Boolean(props.loading)), onClick: () => emit('click') }, slots.default?.())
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
          'data-role': 'users-table',
          'data-col-count': String(props.columns.length),
          'data-scroll-x': String(props.scrollX),
        }, (props.data as Record<string, unknown>[]).map((row, rowIdx) =>
          h('div', { key: rowIdx, 'data-role': `user-row-${row.id}` },
            (props.columns as { render?: (r: unknown) => unknown }[]).map((col, colIdx) =>
              col.render ? h('div', { key: colIdx }, [col.render(row) as never]) : null)),
        ))
      },
    }),
    NDrawer: defineComponent({
      name: 'NDrawer',
      props: { show: Boolean },
      emits: ['update:show'],
      setup(props, { slots }) {
        return () => (props.show ? h('aside', { 'data-role': 'user-drawer' }, slots.default?.()) : null)
      },
    }),
    NDrawerContent: passthrough('NDrawerContent'),
    NDropdown: defineComponent({
      name: 'NDropdown',
      props: { options: { type: Array, default: () => [] } },
      emits: ['select'],
      setup(props, { slots, emit }) {
        return () => h('div', { 'data-role': 'user-more-menu' }, [
          slots.default?.(),
          ...(props.options as { key: string; label: string; disabled?: boolean }[]).map(opt =>
            h('button', {
              'data-role': `menu-${opt.key}`,
              disabled: opt.disabled,
              onClick: () => emit('select', opt.key),
            }, opt.label),
          ),
        ])
      },
    }),
    NEmpty: passthrough('NEmpty'),
    NForm: passthrough('NForm'),
    NFormItem: defineComponent({
      name: 'NFormItem',
      props: { label: { type: String, default: '' } },
      setup(props, { slots }) {
        return () => h('div', { 'data-form-label': props.label }, [h('label', props.label), slots.default?.()])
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
    NModal: defineComponent({
      name: 'NModal',
      props: { show: Boolean },
      setup(props, { slots }) {
        return () => (props.show ? h('div', { 'data-role': 'create-user-modal' }, slots.default?.()) : null)
      },
    }),
    NPagination: defineComponent({
      name: 'NPagination',
      props: { page: { type: Number, default: 1 }, itemCount: { type: Number, default: 0 } },
      emits: ['update:page'],
      setup(props, { emit }) {
        return () => h('div', { 'data-role': 'users-pagination', 'data-count': String(props.itemCount) }, [
          h('button', { 'data-role': 'page-2', onClick: () => emit('update:page', 2) }, '2'),
        ])
      },
    }),
    NSelect: defineComponent({
      name: 'NSelect',
      props: { value: { type: [Number, String, Object], default: null }, options: { type: Array, default: () => [] } },
      emits: ['update:value'],
      setup(props, { emit, attrs }) {
        return () => h('select', {
          ...attrs,
          value: props.value ?? '',
          onChange: (e: Event) => {
            const raw = (e.target as HTMLSelectElement).value
            emit('update:value', raw === '' ? null : Number.isNaN(Number(raw)) ? raw : Number(raw))
          },
        }, [
          h('option', { value: '' }, '全部'),
          ...(props.options as { label: string; value: string | number }[]).map(opt =>
            h('option', { value: String(opt.value) }, opt.label),
          ),
        ])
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

const sampleUsers = [
  {
    id: '101',
    username: 'admin_me',
    nickname: '站长自己',
    avatar: '',
    email: 'admin@example.com',
    phone: '13800138000',
    abstract: '站长简介',
    role: 1,
    status: 1,
    ip: '127.0.0.1',
    addr: '上海',
    created_at: '2026-01-01T00:00:00Z',
    last_login_at: '2026-11-28T08:00:00Z',
    mute_until: '',
  },
  {
    id: '102',
    username: 'reader_bob',
    nickname: '读者小王',
    avatar: '',
    email: 'bob@example.com',
    phone: '',
    abstract: '热爱技术',
    role: 2,
    status: 1,
    ip: '10.0.0.2',
    addr: '北京',
    created_at: '2026-02-01T00:00:00Z',
    last_login_at: '2026-11-28T09:00:00Z',
    mute_until: '2099-01-01T00:00:00Z',
  },
  {
    id: '103',
    username: 'banned_cat',
    nickname: '封禁账号',
    avatar: '',
    email: '',
    phone: '',
    abstract: '',
    role: 2,
    status: 3,
    ip: '10.0.0.3',
    addr: '深圳',
    created_at: '2026-03-01T00:00:00Z',
    last_login_at: '2026-11-28T10:00:00Z',
    mute_until: '',
  },
]

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('useAuthStore', () => ({ currentUser: { id: '101' } }))
  adminApi.getAdminUsers.mockResolvedValue({ list: sampleUsers, count: 3 })
  adminApi.updateAdminUser.mockResolvedValue({})
  adminApi.unmuteAdminUser.mockResolvedValue({})
  adminApi.createAdminUser.mockResolvedValue({})
})

describe('用户管理：单卡 5 列零溢出、搜索筛选分页与行级忙碌隔离', () => {
  it('合并为单卡 5 列（scroll-x <= 880），支持分页与角色/状态筛选', async () => {
    const wrapper = mount(UsersAdminPage)
    await flushPromises()

    expect(wrapper.findAll('[data-role="admin-card-instance"]')).toHaveLength(1)
    const table = wrapper.get('[data-role="users-table"]')
    expect(table.attributes('data-col-count')).toBe('5')
    expect(Number(table.attributes('data-scroll-x'))).toBeLessThanOrEqual(880)
    expect(wrapper.get('[data-role="users-pagination"]').attributes('data-count')).toBe('3')

    // 按角色筛选管理员：走服务端参数 role=1，不再拉 100 条做客户端截断
    adminApi.getAdminUsers.mockResolvedValueOnce({ list: [sampleUsers[0]], count: 1 })
    await wrapper.get('[data-role="users-role-filter"]').setValue('1')
    await flushPromises()
    expect(adminApi.getAdminUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, limit: 20, role: 1 }),
    )
    expect(wrapper.find('[data-role="user-row-101"]').exists()).toBe(true)
    expect(wrapper.find('[data-role="user-row-102"]').exists()).toBe(false)

    // 按状态筛选封禁（status=3）走服务端参数
    adminApi.getAdminUsers.mockResolvedValueOnce({ list: [sampleUsers[2]], count: 1 })
    await wrapper.get('[data-role="users-status-filter"]').setValue('3')
    await flushPromises()
    expect(adminApi.getAdminUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, limit: 20, role: 1, status: 3 }),
    )

    // 按禁言中（muted=true）走服务端参数并支持翻页
    adminApi.getAdminUsers.mockResolvedValueOnce({ list: [sampleUsers[1]], count: 25 })
    await wrapper.get('[data-role="users-status-filter"]').setValue('muted')
    await flushPromises()
    expect(adminApi.getAdminUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, limit: 20, role: 1, muted: true }),
    )
    expect(wrapper.get('[data-role="users-pagination"]').attributes('data-count')).toBe('25')

    adminApi.getAdminUsers.mockResolvedValueOnce({ list: [sampleUsers[1]], count: 25 })
    await wrapper.get('[data-role="page-2"]').trigger('click')
    await flushPromises()
    expect(adminApi.getAdminUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 2, limit: 20, role: 1, muted: true }),
    )
  })

  it('详情抽屉不再重复渲染只读简介行，且单行操作只锁当前行', async () => {
    let resolveBan!: (v: unknown) => void
    adminApi.updateAdminUser.mockImplementationOnce(() => new Promise((resolve) => { resolveBan = resolve }))

    const wrapper = mount(UsersAdminPage)
    await flushPromises()

    // 打开编辑抽屉：不该出现只读块里的 user-detail-abstract
    const editBtn = wrapper.get('[data-role="user-row-102"]').findAll('button').find(b => b.text() === '编辑')!
    await editBtn.trigger('click')
    const drawer = wrapper.get('[data-role="user-drawer"]')
    expect(drawer.find('[data-role="user-detail-abstract"]').exists()).toBe(false)
    expect(drawer.find('[data-form-label="简介"]').exists()).toBe(true)

    // 对用户 102 发起封禁，用户 103 的编辑按钮不受影响
    await wrapper.get('[data-role="user-row-102"]').get('[data-role="menu-ban"]').trigger('click')
    const row102Edit = wrapper.get('[data-role="user-row-102"]').findAll('button').find(b => b.text() === '编辑')!
    const row103Edit = wrapper.get('[data-role="user-row-103"]').findAll('button').find(b => b.text() === '编辑')!
    expect(row102Edit.attributes('disabled')).toBeDefined()
    expect(row103Edit.attributes('disabled')).toBeUndefined()

    resolveBan({})
    await flushPromises()
  })
})
