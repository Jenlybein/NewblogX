import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, inject, provide } from 'vue'

import ReviewImagesPage from '~/pages/review/images.vue'

const adminApi = vi.hoisted(() => ({
  getImages: vi.fn(),
  auditImage: vi.fn(),
  deleteImages: vi.fn(),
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
    defineComponent({ name, setup: (_, { slots, attrs }) => () => h('div', attrs, [slots.header?.(), slots['header-extra']?.(), slots.default?.(), slots.footer?.()]) })

  return {
    NButton: defineComponent({
      name: 'NButton',
      props: { disabled: Boolean, loading: Boolean },
      emits: ['click'],
      setup(props, { slots, emit, attrs }) {
        return () => h('button', { ...attrs, disabled: props.disabled, 'data-loading': String(Boolean(props.loading)), onClick: () => emit('click') }, slots.default?.())
      },
    }),
    NCard: passthrough('NCard'),
    NCheckbox: defineComponent({
      name: 'NCheckbox',
      props: { checked: Boolean },
      emits: ['update:checked'],
      setup(props, { emit, attrs }) {
        return () => h('input', {
          ...attrs,
          type: 'checkbox',
          checked: props.checked,
          onChange: (e: Event) => emit('update:checked', (e.target as HTMLInputElement).checked),
        })
      },
    }),
    NEmpty: defineComponent({
      name: 'NEmpty',
      props: { description: { type: String, default: '' } },
      setup(props) {
        return () => h('div', { 'data-role': 'empty' }, props.description)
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
      props: { show: Boolean, title: { type: String, default: '' } },
      emits: ['update:show'],
      setup(props, { slots, attrs }) {
        return () => (props.show ? h('div', { ...attrs, 'data-role': 'lightbox-modal' }, [slots.default?.(), slots.footer?.()]) : null)
      },
    }),
    NPagination: defineComponent({
      name: 'NPagination',
      props: { page: { type: Number, default: 1 }, itemCount: { type: Number, default: 0 } },
      emits: ['update:page'],
      setup(props, { emit }) {
        return () => h('div', { 'data-role': 'pagination', 'data-count': String(props.itemCount) }, [
          h('button', { 'data-role': 'page-2', onClick: () => emit('update:page', 2) }, '2'),
        ])
      },
    }),
    NSpace: passthrough('NSpace'),
    NSpin: passthrough('NSpin'),
    NTabs: defineComponent({
      name: 'NTabs',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { slots, emit }) {
        provide('tab-select', (v: string) => emit('update:value', v))
        return () => h('div', { 'data-role': 'queue-tabs', 'data-value': props.value }, slots.default?.())
      },
    }),
    NTab: defineComponent({
      name: 'NTab',
      props: { name: { type: String, required: true } },
      setup(props, { slots }) {
        const select = inject<(v: string) => void>('tab-select', () => {})
        return () => h('button', { 'data-role': `tab-${props.name}`, onClick: () => select(props.name) }, slots.default?.())
      },
    }),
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

const sampleImages = [
  {
    id: 'img-1',
    url: 'https://cdn.example.com/1.png',
    file_name: 'cover-1.png',
    object_key: 'uploads/cover-1.png',
    user_id: 'u-1001',
    audit_status: 'pending',
    audit_label: '待审核',
    created_at: '2026-11-28T10:00:00Z',
  },
  {
    id: 'img-2',
    url: 'https://cdn.example.com/2.png',
    file_name: 'banner-2.png',
    object_key: 'uploads/banner-2.png',
    user_id: 'u-1002',
    audit_status: 'review',
    audit_label: '疑似',
    created_at: '2026-11-28T11:00:00Z',
  },
]

beforeEach(() => {
  vi.clearAllMocks()
  adminApi.getImages.mockResolvedValue({ list: sampleImages, count: 24 })
  adminApi.auditImage.mockResolvedValue({})
  adminApi.deleteImages.mockResolvedValue({})
})

describe('图片审核：视觉卡片网格、Lightbox 与单卡隔离忙碌态', () => {
  it('展示视觉卡片网格与完整分页，切换已驳回队列后拉取 block 状态', async () => {
    const wrapper = mount(ReviewImagesPage)
    await flushPromises()

    expect(adminApi.getImages).toHaveBeenCalledWith(expect.objectContaining({ status: 'pending,review', page: 1 }))
    expect(wrapper.findAll('[data-role="image-audit-card"]')).toHaveLength(2)
    expect(wrapper.get('[data-role="pagination"]').attributes('data-count')).toBe('24')

    await wrapper.get('[data-role="tab-blocked"]').trigger('click')
    await flushPromises()
    expect(adminApi.getImages).toHaveBeenLastCalledWith(expect.objectContaining({ status: 'block', page: 1 }))
  })

  it('点击图片打开 Lightbox 预览原图与元信息', async () => {
    const wrapper = mount(ReviewImagesPage)
    await flushPromises()

    expect(wrapper.find('[data-role="lightbox-modal"]').exists()).toBe(false)
    await wrapper.findAll('[data-role="image-preview-trigger"]')[0]!.trigger('click')
    await flushPromises()

    const modal = wrapper.get('[data-role="lightbox-modal"]')
    expect(modal.text()).toContain('cover-1.png')
    expect(modal.find('img').attributes('src')).toBe('https://cdn.example.com/1.png')
  })

  it('单卡放行时只锁定当前卡片，不锁死其他卡片', async () => {
    let resolveAudit!: (v: unknown) => void
    adminApi.auditImage.mockImplementationOnce(() => new Promise((resolve) => { resolveAudit = resolve }))

    const wrapper = mount(ReviewImagesPage)
    await flushPromises()

    const cards = wrapper.findAll('[data-role="image-audit-card"]')
    const card1Approve = cards[0]!.findAll('button').find(b => b.text() === '放行')!
    const card2Approve = cards[1]!.findAll('button').find(b => b.text() === '放行')!

    await card1Approve.trigger('click')
    expect(card1Approve.attributes('disabled')).toBeDefined()
    expect(card2Approve.attributes('disabled')).toBeUndefined()

    resolveAudit({})
    await flushPromises()
  })

  it('勾选多张卡片后浮现批量处置栏并支持批量放行', async () => {
    const wrapper = mount(ReviewImagesPage)
    await flushPromises()

    expect(wrapper.find('[data-role="image-batch-bar"]').exists()).toBe(false)
    const checkboxes = wrapper.findAll('[data-role="image-select-checkbox"]')
    await checkboxes[0]!.setValue(true)
    await checkboxes[1]!.setValue(true)

    const batchBar = wrapper.get('[data-role="image-batch-bar"]')
    expect(batchBar.text()).toContain('2')

    const batchApproveBtn = batchBar.findAll('button').find(b => b.text().includes('批量放行'))!
    await batchApproveBtn.trigger('click')
    await flushPromises()

    expect(adminApi.auditImage).toHaveBeenCalledWith('img-1', 'approve')
    expect(adminApi.auditImage).toHaveBeenCalledWith('img-2', 'approve')
  })
})
