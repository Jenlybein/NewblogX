import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ReviewContentFilterPage from '~/pages/review/content-filter.vue'

const adminApi = vi.hoisted(() => ({
  getContentFilterHits: vi.fn(),
  handleContentFilterHit: vi.fn(),
  handleContentFilterHits: vi.fn(),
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
    table: { role: 'risk-table', rowRole: 'risk-row', selectableRowKey: 'hit-1' },
    drawerRole: 'risk-drawer',
    drawerDetailedContent: true,
  })
})

const sampleHit = {
  id: 'hit-1',
  created_at: '2026-11-28T10:00:00Z',
  surface: 'article',
  content_id: 'art-1001',
  user_id: 'u-1001',
  user_nickname: '测试作者',
  status: 'pending',
  hit_count: 2,
  handler_id: '',
  handled_at: '',
  note: '',
  words: [
    {
      word: '违禁词A',
      tier: 'block',
      category: 'fraud',
      snippets: [{ text: '这是一段包含违禁词A的正文', start: 6, end: 10 }],
    },
    {
      word: '观察词B',
      tier: 'watch',
      category: 'gambling',
      snippets: [{ text: '另一句触发观察词B的片段', start: 5, end: 9 }],
    },
  ],
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getContentFilterHits.mockResolvedValue({
    list: [sampleHit],
    count: 1,
    top_users: [{ user_id: 'u-1001', user_nickname: '测试作者', hit_count: 5 }],
  })
  adminApi.handleContentFilterHit.mockResolvedValue({ already_handled: false })
  adminApi.handleContentFilterHits.mockResolvedValue({ results: [{ id: 'hit-1', ok: true, message: '' }] })
})

describe('关键词风险：单卡精简布局、6 列零溢出与抽屉闭环处置', () => {
  it('合并为单张卡片、表格压至 6 列且移除错误方向文案与 4 行底部长文', async () => {
    const wrapper = mount(ReviewContentFilterPage)
    await flushPromises()

    expect(wrapper.findAll('[data-role="admin-card-instance"]')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('勾选上方')
    expect(wrapper.text()).not.toContain('删除不可逆：原文已被替换成等长')

    const table = wrapper.get('[data-role="risk-table"]')
    expect(table.attributes('data-col-count')).toBe('6')
    expect(Number(table.attributes('data-scroll-x'))).toBeLessThanOrEqual(880)

    // 未勾选时不显示批量处置条
    expect(wrapper.find('[data-role="risk-batch-bar"]').exists()).toBe(false)
    await wrapper.get('[data-role="select-first-row"]').trigger('click')
    expect(wrapper.find('[data-role="risk-batch-bar"]').exists()).toBe(true)
  })

  it('详情抽屉区分拦截词(红)与观察词(黄)高亮，并在底部提供完整处置动作', async () => {
    const wrapper = mount(ReviewContentFilterPage)
    await flushPromises()

    const openBtn = wrapper.findAll('button').find(b => b.text() === '处置' || b.text() === '查看')!
    await openBtn.trigger('click')
    await flushPromises()

    const drawer = wrapper.get('[data-role="risk-drawer"]')
    expect(drawer.find('.risk-hit--block').text()).toBe('违禁词A')
    expect(drawer.find('.risk-hit--watch').text()).toBe('观察词B')

    const footer = drawer.get('[data-role="drawer-footer"]')
    expect(footer.text()).toContain('放行')
    expect(footer.text()).toContain('删除文章')
    expect(footer.text()).toContain('禁言')
    expect(footer.text()).toContain('封禁')

    // 点击抽屉底部禁言按钮直接发起处置
    const muteTrigger = footer.findAll('[data-role="popconfirm"]').find(el => el.text().includes('禁言'))!
    await muteTrigger.trigger('click')
    await flushPromises()

    expect(adminApi.handleContentFilterHit).toHaveBeenCalledWith('hit-1', expect.objectContaining({
      action: 'mute',
      mute_days: 7,
    }))
  })
})
