import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import BannersPage from '~/pages/media/banners.vue'
import type { BannerModel } from '~/types/api'

const { messageMock, dialogMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  adminApi: {
    getBanners: vi.fn(),
    updateBanner: vi.fn(),
    deleteBanners: vi.fn(),
  },
}))

vi.mock('~/services/admin', () => adminApi)
vi.mock('~/components/media/BannerFormModal.vue', () => ({
  default: { name: 'BannerFormModal', props: ['show', 'mode', 'banner'], template: '<div data-role="banner-modal-stub" />' },
}))

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function makeBanner(overrides: Partial<BannerModel> = {}): BannerModel {
  return {
    id: 'b1',
    cover: 'https://cdn.test/banner-1.jpg',
    cover_image_id: 'img-1',
    title: '春季专题轮播',
    href: '/article/101',
    show: true,
    created_at: '2026-12-01T08:00:00+08:00',
    updated_at: '2026-12-01T09:00:00+08:00',
    deleted_at: null,
    ...overrides,
  } as BannerModel
}

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getBanners.mockResolvedValue({
    list: [
      makeBanner({ id: 'b1', title: '第一屏轮播', show: true }),
      makeBanner({ id: 'b2', title: '', href: 'https://example.com', show: false }),
    ],
    has_more: true,
  })
  adminApi.updateBanner.mockResolvedValue(undefined)
  adminApi.deleteBanners.mockResolvedValue(undefined)
})

describe('轮播运营页重构（2 列 16:9 视觉卡片画廊 + 行内开关 + NPagination）', () => {
  it('以 2 列视觉卡片画廊渲染，不再使用 NDataTable，也不再在尺寸回调中克隆整表数组', async () => {
    const wrapper = mount(BannersPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    expect(wrapper.find('.banner-grid').exists()).toBe(true)
    expect(wrapper.findAll('[data-role="banner-card"]')).toHaveLength(2)
    expect(wrapper.findComponent({ name: 'DataTable' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'Pagination' }).exists()).toBe(true)
    expect(wrapper.text()).toContain('第一屏轮播')
    expect(wrapper.text()).toContain('未填写')

    const source = readFileSync(join(process.cwd(), 'app/pages/media/banners.vue'), 'utf8')
    expect(source).not.toContain('banners.value = [...banners.value]')
  })

  it('行内显隐开关直接提交整体更新，保留封面与标题字段', async () => {
    const wrapper = mount(BannersPage, { global: { stubs: { teleport: true } } })
    await flushPromises()

    await wrapper.get('[data-role="toggle-banner-b1"]').trigger('click')
    await flushPromises()

    expect(adminApi.updateBanner).toHaveBeenCalledWith('b1', {
      cover_image_id: 'img-1',
      title: '第一屏轮播',
      href: '/article/101',
      show: false,
    })
    expect(messageMock.success).toHaveBeenCalled()
  })
})
