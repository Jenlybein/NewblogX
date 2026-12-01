import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import MediaImagesPage from '~/pages/media/images.vue'
import type { ImageListItem } from '~/types/api'

const { messageMock, dialogMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  adminApi: {
    getImages: vi.fn(),
    deleteImages: vi.fn(),
  },
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function makeImage(overrides: Partial<ImageListItem> = {}): ImageListItem {
  return {
    id: 'img1',
    url: 'https://cdn.test/photo-1.webp',
    file_name: 'hero-banner.webp',
    object_key: 'myblogx/images/20261201/hero-banner.webp',
    size: 204800,
    audit_status: 'pass',
    audit_label: '已通过',
    created_at: '2026-12-01T10:00:00+08:00',
    ...overrides,
  } as ImageListItem
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getImages.mockResolvedValue({
    list: [
      makeImage({ id: 'img1', file_name: 'cover-a.webp', url: 'https://cdn.test/a.webp' }),
      makeImage({ id: 'img2', file_name: 'cover-b.webp', url: 'https://cdn.test/b.webp' }),
    ],
    count: 42,
  })
  adminApi.deleteImages.mockResolvedValue(undefined)
})

describe('图片资源库重构（4–5 列视觉画廊、Lightbox、一键复制、多选批量删与标准分页）', () => {
  it('默认以视觉缩略图画廊渲染，去除冗余「已通过」状态，带 NPagination 与圆圈 i 说明', async () => {
    const wrapper = mount(MediaImagesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    expect(wrapper.find('.image-gallery').exists()).toBe(true)
    expect(wrapper.findAll('[data-role="image-asset-card"]')).toHaveLength(2)
    expect(wrapper.findComponent({ name: 'Pagination' }).exists()).toBe(true)
    expect(wrapper.find('.admin-info-tip').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('已通过')
    expect(wrapper.text()).toContain('cover-a.webp')
  })

  it('点击缩略图打开 Lightbox 预览弹窗，一键复制链接写入剪贴板并提示', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const wrapper = mount(MediaImagesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    await wrapper.get('[data-role="image-copy-img1"]').trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith('https://cdn.test/a.webp')
    expect(messageMock.success).toHaveBeenCalled()

    await wrapper.get('[data-role="image-preview-img1"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-role="image-lightbox-img"]').attributes('src')).toBe('https://cdn.test/a.webp')
  })

  it('支持勾选多张图片批量删除，并可切换到紧凑列表视图（scroll-x <= 880）', async () => {
    const wrapper = mount(MediaImagesPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    await wrapper.get('[data-role="image-select-img1"]').trigger('click')
    await wrapper.get('[data-role="image-select-img2"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-role="image-batch-delete"]').trigger('click')
    const confirm = dialogMock.warning.mock.calls[0]![0] as { onPositiveClick: () => Promise<void> }
    await confirm.onPositiveClick()
    await flushPromises()

    expect(adminApi.deleteImages).toHaveBeenCalledWith(['img1', 'img2'])

    await wrapper.get('[data-role="image-view-list"]').trigger('click')
    await flushPromises()
    const table = wrapper.findComponent({ name: 'DataTable' })
    expect(table.exists()).toBe(true)
    expect(Number(table.props('scrollX'))).toBeLessThanOrEqual(880)
  })
})
