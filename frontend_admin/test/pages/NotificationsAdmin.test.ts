import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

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
vi.mock('~/components/admin/AdminInfoTip.vue', async () => (await import('../helpers/naiveStubs')).createAdminInfoTipStub())

vi.mock('naive-ui', async () => {
  const { createAdminPageNaiveStubs } = await import('../helpers/naiveStubs')
  return createAdminPageNaiveStubs({
    messageMock,
    dialogMock,
    cardRole: 'admin-card-instance',
    table: { role: 'notif-table', rowRole: 'notif-row', includeColTitles: true },
    drawerRole: 'notif-drawer',
    drawerDetailedContent: true,
    emptyRole: 'notif-empty',
    pagination: { role: 'notif-pagination', countMode: 'pageCount' },
  })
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
