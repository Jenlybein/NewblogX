import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import HotTopPage from '~/pages/articles/hot-top.vue'
import type { HotTopAdminItem } from '~/types/api'

const { messageMock, dialogMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  adminApi: {
    getAdminHotTop: vi.fn(),
    updateHotTopOrder: vi.fn(),
    removeArticleHotTop: vi.fn(),
  },
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function item(overrides: Partial<HotTopAdminItem> = {}): HotTopAdminItem {
  return {
    article_id: 'a1',
    title: '第一篇置顶',
    cover: 'https://cdn.test/1.jpg',
    sort_order: 1,
    stale: false,
    ...overrides,
  } as HotTopAdminItem
}

function mountHotTop() {
  return mount(HotTopPage, {
    global: {
      stubs: {
        teleport: true,
        VueDraggable: {
          name: 'VueDraggable',
          props: ['modelValue', 'handle', 'animation', 'ghostClass'],
          emits: ['update:modelValue', 'end'],
          template: '<div data-role="hot-top-draggable"><slot /></div>',
        },
      },
    },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getAdminHotTop.mockResolvedValue({
    list: [
      item({ article_id: 'a1', title: '文章一', sort_order: 1, stale: false }),
      item({ article_id: 'a2', title: '文章二（失效）', sort_order: 2, stale: true }),
    ],
    count: 2,
  })
  adminApi.updateHotTopOrder.mockResolvedValue(undefined)
  adminApi.removeArticleHotTop.mockResolvedValue(undefined)
})

describe('热门置顶页重构（紧凑拖拽排序槽位）', () => {
  it('使用紧凑排序槽位展示 #1..#N、已置顶计数胶囊与圆圈 i 说明，不残留常驻 3 行 .admin-hint', async () => {
    const wrapper = mountHotTop()
    await flushPromises()

    expect(wrapper.find('.admin-hint').exists()).toBe(false)
    expect(wrapper.find('.admin-info-tip').exists()).toBe(true)
    expect(wrapper.text()).toContain('已置顶 2 / 12')
    expect(wrapper.text()).toContain('#1')
    expect(wrapper.text()).toContain('#2')
    expect(wrapper.text()).toContain('文章一')
    expect(wrapper.text()).toContain('已失效')
    expect(wrapper.findAll('[data-role="hot-top-slot"]')).toHaveLength(2)
  })

  it('破图时触发 onError 退化为空白兜底而非碎图', async () => {
    const wrapper = mountHotTop()
    await flushPromises()

    const firstImg = wrapper.find('[data-role="hot-top-slot"] img')
    expect(firstImg.exists()).toBe(true)
    await firstImg.trigger('error')
    await flushPromises()

    const firstSlot = wrapper.findAll('[data-role="hot-top-slot"]')[0]!
    expect(firstSlot.find('img').exists()).toBe(false)
    expect(firstSlot.find('.hot-top-slot__cover-fallback').exists()).toBe(true)
  })

  it('下移重排提交完整序列（含失效项）并静默同步，不闪全表加载态', async () => {
    const wrapper = mountHotTop()
    await flushPromises()

    await wrapper.get('[data-role="hot-top-down-a1"]').trigger('click')
    await flushPromises()

    expect(adminApi.updateHotTopOrder).toHaveBeenCalledWith(['a2', 'a1'])
    expect(messageMock.success).toHaveBeenCalledWith('顺序已保存')
    expect(wrapper.find('[data-role="hot-top-loading"]').exists()).toBe(false)
  })

  it('拖拽结束直接提交当前列表顺序', async () => {
    const wrapper = mountHotTop()
    await flushPromises()

    const draggable = wrapper.findComponent({ name: 'VueDraggable' })
    draggable.vm.$emit('update:modelValue', [
      item({ article_id: 'a2', title: '文章二（失效）', sort_order: 2, stale: true }),
      item({ article_id: 'a1', title: '文章一', sort_order: 1, stale: false }),
    ])
    draggable.vm.$emit('end')
    await flushPromises()

    expect(adminApi.updateHotTopOrder).toHaveBeenCalledWith(['a2', 'a1'])
  })
})
