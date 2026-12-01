import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import CommentManager from '~/components/articles/CommentManager.vue'
import type { AdminCommentItem } from '~/types/api'

const { messageMock, dialogMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  adminApi: {
    getAdminComments: vi.fn(),
    removeAdminComments: vi.fn(),
    muteCommentUser: vi.fn(),
    banCommentUser: vi.fn(),
  },
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function makeComment(overrides: Partial<AdminCommentItem> = {}): AdminCommentItem {
  return {
    id: 'cm1',
    content: '这是一条非常长的测试评论内容，'.repeat(12),
    article_id: 'art1',
    article_title: '测试文章标题',
    user_id: '198765432109876543',
    user_nickname: '读者小明',
    created_at: '2026-12-01T09:30:00+08:00',
    deleted: false,
    ...overrides,
  } as AdminCommentItem
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getAdminComments.mockResolvedValue({
    list: [makeComment()],
    has_more: false,
  })
  adminApi.removeAdminComments.mockResolvedValue({ succeeded: 1, failed: [] })
  adminApi.muteCommentUser.mockResolvedValue({ muted_until: '2026-12-08T09:30:00+08:00' })
  adminApi.banCommentUser.mockResolvedValue({})
})

describe('评论管理重构（全宽布局、圆圈 i 说明、紧凑 900px 表格与全文抽屉）', () => {
  it('不再套 .admin-settings-panel 窄容器，也不展示顶部常驻 NAlert，改用圆圈 i 说明', async () => {
    const wrapper = mount(CommentManager, { global: { stubs: { teleport: true } } })
    await flushPromises()

    expect(wrapper.find('.admin-settings-panel').exists()).toBe(false)
    expect(wrapper.find('.n-alert').exists()).toBe(false)
    expect(wrapper.find('.admin-info-tip').exists()).toBe(true)
  })

  it('表格宽度 <= 900px（1280px 零溢出），评论 2 行截断，用户 ID 缩短可点击复制', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const wrapper = mount(CommentManager, { global: { stubs: { teleport: true } } })
    await flushPromises()

    const table = wrapper.findComponent({ name: 'DataTable' })
    expect(Number(table.props('scrollX'))).toBeLessThanOrEqual(900)
    expect(wrapper.find('.comment-admin__text--clamped').exists()).toBe(true)

    const copyBtn = wrapper.get('[data-role="comment-copy-uid-cm1"]')
    expect(copyBtn.text()).toContain('198765...6543')
    await copyBtn.trigger('click')
    await flushPromises()

    expect(writeText).toHaveBeenCalledWith('198765432109876543')
    expect(messageMock.success).toHaveBeenCalled()
  })

  it('点击评论正文打开全文抽屉查看完整内容', async () => {
    const wrapper = mount(CommentManager, { global: { stubs: { teleport: true } } })
    await flushPromises()

    await wrapper.get('[data-role="comment-view-cm1"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-role="comment-detail-content"]').text()).toContain('这是一条非常长的测试评论内容')
  })

  it('首次加载中显示加载态而不是把 NEmpty 当加载指示器', async () => {
    adminApi.getAdminComments.mockReturnValue(new Promise(() => {}))
    const wrapper = mount(CommentManager, { global: { stubs: { teleport: true } } })

    expect(wrapper.find('.n-empty').exists()).toBe(false)
    expect(wrapper.find('[data-role="comment-admin-loading"]').exists()).toBe(true)
  })
})
