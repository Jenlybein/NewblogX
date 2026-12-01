import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, inject, provide } from 'vue'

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
    defineComponent({ name, setup: (_, { slots, attrs }) => () => h('div', attrs, [slots.header?.(), slots.default?.(), slots.footer?.()]) })

  return {
    NButton: defineComponent({
      name: 'NButton',
      props: { disabled: Boolean, loading: Boolean },
      emits: ['click'],
      setup(props, { slots, emit, attrs }) {
        return () => h('button', { ...attrs, disabled: props.disabled, onClick: () => emit('click') }, slots.default?.())
      },
    }),
    NCard: passthrough('NCard'),
    NDataTable: defineComponent({
      name: 'NDataTable',
      props: {
        columns: { type: Array, default: () => [] },
        data: { type: Array, default: () => [] },
        scrollX: { type: Number, default: 0 },
      },
      setup(props) {
        return () => h('div', {
          'data-role': 'appeals-table',
          'data-col-count': String(props.columns.length),
          'data-scroll-x': String(props.scrollX),
          'data-first-col': String((props.columns[0] as { title?: string } | undefined)?.title || ''),
        }, (props.data as Record<string, unknown>[]).map((row, rowIdx) =>
          h('div', { key: rowIdx, 'data-role': 'appeal-row' },
            (props.columns as { render?: (r: unknown) => unknown }[]).map((col, colIdx) =>
              col.render ? h('div', { key: colIdx }, [col.render(row) as never]) : null)),
        ))
      },
    }),
    NEmpty: defineComponent({
      name: 'NEmpty',
      props: { description: { type: String, default: '' } },
      setup(props) {
        return () => h('div', { 'data-role': 'appeals-empty' }, props.description)
      },
    }),
    NInput: defineComponent({
      name: 'NInput',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { emit, attrs }) {
        return () => h('textarea', { ...attrs, value: props.value, onInput: (e: Event) => emit('update:value', (e.target as HTMLTextAreaElement).value) })
      },
    }),
    NModal: defineComponent({
      name: 'NModal',
      props: { show: Boolean, title: { type: String, default: '' } },
      emits: ['update:show'],
      setup(props, { slots }) {
        return () => (props.show ? h('div', { 'data-role': 'appeal-reject-modal' }, [slots.default?.(), slots.footer?.()]) : null)
      },
    }),
    NPagination: defineComponent({
      name: 'NPagination',
      props: { page: { type: Number, default: 1 }, itemCount: { type: Number, default: 0 } },
      emits: ['update:page'],
      setup(props, { emit }) {
        return () => h('div', { 'data-role': 'appeals-pagination', 'data-count': String(props.itemCount) }, [
          h('button', { 'data-role': 'page-2', onClick: () => emit('update:page', 2) }, '2'),
        ])
      },
    }),
    NSpace: passthrough('NSpace'),
    NTabs: defineComponent({
      name: 'NTabs',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { slots, emit }) {
        provide('tab-select', (v: string) => emit('update:value', v))
        return () => h('div', { 'data-role': 'appeal-status-tabs', 'data-value': props.value }, slots.default?.())
      },
    }),
    NTab: defineComponent({
      name: 'NTab',
      props: { name: { type: String, required: true } },
      setup(props, { slots }) {
        const select = inject<(v: string) => void>('tab-select', () => {})
        return () => h('button', { 'data-role': `appeal-tab-${props.name}`, onClick: () => select(props.name) }, slots.default?.())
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
