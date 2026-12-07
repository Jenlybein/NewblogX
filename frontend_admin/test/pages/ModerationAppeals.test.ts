import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ModerationAppealsPage from '~/pages/moderation/appeals.vue'

const adminApi = vi.hoisted(() => ({
  getModerationAppeals: vi.fn(),
  handleModerationAppeal: vi.fn(),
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
    table: { role: 'appeals-table', rowRole: 'appeal-row', includeFirstCol: true },
    emptyRole: 'appeals-empty',
    inputTag: 'textarea',
    modalRole: 'appeal-reject-modal',
    pagination: { role: 'appeals-pagination', countMode: 'itemCount' },
    tabs: { role: 'appeal-status-tabs', tabRolePrefix: 'appeal-tab-' },
  })
})

const sampleAppeal = {
  id: '900001',
  event_id: '800002',
  user_id: '700003',
  reason: '我是引用技术文档里的常见术语，并非违规广告内容，请人工复核。',
  status: 'pending',
  note: '',
  created_at: '2026-11-28T10:00:00Z',
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getModerationAppeals.mockResolvedValue({ list: [sampleAppeal] })
  adminApi.handleModerationAppeal.mockResolvedValue({ ...sampleAppeal, status: 'rejected' })
})

describe('申诉处置：4 列高可读队列、弹窗填驳回理由与分页', () => {
  it('精简为 4 列以申诉理由领衔（无表格行内输入框），并支持分页与空态', async () => {
    const wrapper = mount(ModerationAppealsPage)
    await flushPromises()

    const table = wrapper.get('[data-role="appeals-table"]')
    expect(table.attributes('data-col-count')).toBe('4')
    expect(Number(table.attributes('data-scroll-x'))).toBeLessThanOrEqual(720)
    expect(table.attributes('data-first-col')).toBe('申诉理由')
    expect(table.find('textarea').exists()).toBe(false)
    expect(table.text()).toContain('引用技术文档')
    expect(wrapper.get('[data-role="appeals-pagination"]').attributes('data-count')).toBe('1')
  })

  it('点击驳回打开理由弹窗，提交非空理由后调用处置接口', async () => {
    const wrapper = mount(ModerationAppealsPage)
    await flushPromises()

    const rejectBtn = wrapper.get('[data-role="appeal-row"]').findAll('button').find(b => b.text() === '驳回')!
    await rejectBtn.trigger('click')

    const modal = wrapper.get('[data-role="appeal-reject-modal"]')
    const textarea = modal.get('textarea')
    await textarea.setValue('经核查正文确实包含外链导流内容')

    const confirmBtn = modal.findAll('button').find(b => b.text() === '确认驳回')!
    await confirmBtn.trigger('click')
    await flushPromises()

    expect(adminApi.handleModerationAppeal).toHaveBeenCalledWith('900001', {
      approve: false,
      note: '经核查正文确实包含外链导流内容',
    })
  })
})
