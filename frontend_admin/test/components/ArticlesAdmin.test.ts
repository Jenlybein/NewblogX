import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ArticlesPage from '~/pages/articles/index.vue'
import ForceDemoteModal from '~/components/articles/ForceDemoteModal.vue'
import type { SearchArticleItem } from '~/types/api'

const { messageMock, dialogMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  adminApi: {
    searchAdminArticles: vi.fn(),
    getAdminHotTop: vi.fn(),
    addArticleHotTop: vi.fn(),
    removeArticleHotTop: vi.fn(),
    setArticleAdminVisibility: vi.fn(),
    deleteAdminArticles: vi.fn(),
    forceDemoteArticle: vi.fn(),
  },
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function makeArticle(overrides: Partial<SearchArticleItem> = {}): SearchArticleItem {
  return {
    id: 'a1',
    title: '第一篇测试文章',
    abstract: '简短摘要内容',
    cover: '',
    publish_status: 3,
    visibility_status: 'visible',
    updated_at: '2026-12-01T10:00:00+08:00',
    author: { id: 'u1', nickname: '作者甲', avatar: '' },
    ...overrides,
  } as SearchArticleItem
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.searchAdminArticles.mockResolvedValue({
    list: [
      makeArticle({ id: 'a1', title: '置顶公开文章', visibility_status: 'visible' }),
      makeArticle({ id: 'a2', title: '普通隐藏文章', visibility_status: 'admin_hidden' }),
    ],
    pagination: { total: 2, page: 1, limit: 10 },
  })
  adminApi.getAdminHotTop.mockResolvedValue({
    list: [{ article_id: 'a1', title: '置顶公开文章', cover: '', sort_order: 1, stale: false }],
    count: 1,
  })
  adminApi.forceDemoteArticle.mockResolvedValue({})
})

describe('文章列表页重构（单卡、状态快筛、去噪与 1280px 零溢出）', () => {
  it('合并搜索栏与列表为单卡，隐藏「未置顶」噪点并仅对已置顶项展示徽标', async () => {
    const wrapper = mount(ArticlesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    expect(wrapper.findAll('.admin-card')).toHaveLength(1)
    expect(wrapper.text()).toContain('置顶公开文章')
    expect(wrapper.text()).toContain('已置顶')
    expect(wrapper.text()).not.toContain('未置顶')
  })

  it('点击发布状态筛选芯片按 status 参数重新查询，可见性芯片筛选当前列表', async () => {
    const wrapper = mount(ArticlesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    await wrapper.get('[data-role="article-status-filter-3"]').trigger('click')
    await flushPromises()
    expect(adminApi.searchAdminArticles).toHaveBeenLastCalledWith(
      expect.objectContaining({ status: 3, page: 1 }),
    )

    await wrapper.get('[data-role="article-visibility-filter-admin_hidden"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('普通隐藏文章')
    expect(wrapper.text()).not.toContain('置顶公开文章')
  })

  it('紧凑封面盒与无溢出表格宽度（scroll-x <= 900）', async () => {
    const wrapper = mount(ArticlesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    expect(wrapper.find('.article-row-cover').exists()).toBe(true)
    const table = wrapper.findComponent({ name: 'DataTable' })
    expect(Number(table.props('scrollX'))).toBeLessThanOrEqual(900)
  })
})

describe('ForceDemoteModal：压平嵌套并校验退回原因', () => {
  it('弹窗内不嵌套 .admin-settings-panel 或内层 NCard，空原因禁止提交，填写后调用接口', async () => {
    const wrapper = mount(ForceDemoteModal, {
      props: { show: true, articleId: 'a9', articleTitle: '误审文章' },
      global: { stubs: { teleport: true } },
    })
    await flushPromises()

    expect(wrapper.find('.admin-settings-panel').exists()).toBe(false)
    expect(wrapper.findAll('.admin-card')).toHaveLength(0)

    const submitBtn = wrapper.get('[data-role="force-demote-submit"]')
    expect(submitBtn.attributes('disabled')).toBeDefined()

    await wrapper.get('[data-role="force-demote-reason"] textarea').setValue('存在敏感表述，需修改后重发')
    await wrapper.get('[data-role="force-demote-submit"]').trigger('click')
    await flushPromises()

    expect(adminApi.forceDemoteArticle).toHaveBeenCalledWith('a9', { reason: '存在敏感表述，需修改后重发' })
    expect(wrapper.emitted('done')).toHaveLength(1)
    expect(wrapper.emitted('update:show')?.at(-1)).toEqual([false])
  })
})
