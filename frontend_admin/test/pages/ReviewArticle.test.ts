import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, inject, provide } from 'vue'

import ReviewArticlePage from '~/pages/review/article.vue'

const adminApi = vi.hoisted(() => ({
  getArticleReviewReasons: vi.fn(),
  getArticleReviewTasks: vi.fn(),
  batchReviewArticleTasks: vi.fn(),
  reviewArticleTask: vi.fn(),
  getReviewTaskContent: vi.fn(),
}))

const readSectionMock = vi.hoisted(() => vi.fn())
const messageMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }))
const dialogMock = vi.hoisted(() => ({
  warning: vi.fn((opts: { onPositiveClick?: () => Promise<void> | void }) => opts.onPositiveClick?.()),
}))

vi.mock('~/services/admin', () => adminApi)
vi.mock('~/services/runtimeConfigTransport', () => ({
  createHttpRuntimeConfigTransport: () => ({ readSection: readSectionMock }),
}))
vi.mock('~/components/admin/AdminInfoTip.vue', () => ({
  default: defineComponent({
    name: 'AdminInfoTip',
    props: { text: { type: String, default: '' } },
    setup(props) {
      return () => h('span', { 'data-role': 'admin-info-tip', 'data-text': props.text })
    },
  }),
}))
vi.mock('~/components/articles/ForceDemoteModal.vue', () => ({
  default: defineComponent({ name: 'ForceDemoteModal', setup: () => () => null }),
}))
vi.mock('~/components/review/ReviewBodyPreview.vue', () => ({
  default: defineComponent({
    name: 'ReviewBodyPreview',
    props: { show: Boolean, task: { type: Object, default: null } },
    emits: ['update:show', 'approve', 'reject', 'demote'],
    setup(props, { emit }) {
      return () => (props.show && props.task
        ? h('aside', { 'data-role': 'article-review-drawer' }, [
            h('span', (props.task as { article_title?: string }).article_title),
            h('button', { 'data-role': 'drawer-approve', onClick: () => emit('approve', props.task) }, '通过'),
          ])
        : null)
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
    NCard: defineComponent({
      name: 'NCard',
      setup(_, { slots, attrs }) {
        return () => h('section', { ...attrs, 'data-role': 'admin-card-instance' }, [slots.header?.(), slots.default?.()])
      },
    }),
    NDataTable: defineComponent({
      name: 'NDataTable',
      props: {
        columns: { type: Array, default: () => [] },
        data: { type: Array, default: () => [] },
        scrollX: { type: Number, default: 0 },
      },
      setup(props) {
        return () => h('div', {
          'data-role': 'article-review-table',
          'data-col-count': String(props.columns.length),
          'data-scroll-x': String(props.scrollX),
          'data-col-keys': (props.columns as { key?: string; type?: string }[]).map(c => c.key || c.type).join(','),
        }, (props.data as Record<string, unknown>[]).map((row, rowIdx) =>
          h('div', { key: rowIdx, 'data-role': `review-row-${row.status}` },
            (props.columns as { render?: (r: unknown) => unknown }[]).map((col, colIdx) =>
              col.render ? h('div', { key: colIdx }, [col.render(row) as never]) : null)),
        ))
      },
    }),
    NEmpty: passthrough('NEmpty'),
    NInput: passthrough('NInput'),
    NModal: defineComponent({
      name: 'NModal',
      props: { show: Boolean },
      setup(props, { slots }) {
        return () => (props.show ? h('div', { 'data-role': 'reject-modal' }, slots.default?.()) : null)
      },
    }),
    NSelect: passthrough('NSelect'),
    NSpace: passthrough('NSpace'),
    NTabs: defineComponent({
      name: 'NTabs',
      props: { value: { type: String, default: '' } },
      emits: ['update:value'],
      setup(props, { slots, emit }) {
        provide('tab-select', (v: string) => emit('update:value', v))
        return () => h('div', { 'data-role': 'status-tabs', 'data-value': props.value }, slots.default?.())
      },
    }),
    NTab: defineComponent({
      name: 'NTab',
      props: { name: { type: String, required: true } },
      setup(props, { slots }) {
        const select = inject<(v: string) => void>('tab-select', () => {})
        return () => h('button', { 'data-role': `status-tab-${props.name}`, onClick: () => select(props.name) }, slots.default?.())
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

const pendingTask = {
  id: 'task-1',
  article_id: 'art-1',
  article_title: '待审文章标题',
  author_name: '作者A',
  source: 'create',
  status: 'pending',
  created_at: '2026-11-28T10:00:00Z',
  quality_score: 65,
  quality_pass_score: 52,
  risk_level: 'low',
  risk_labels: [],
  compliance: { verdict: 'clean' },
}

const rejectedTask = {
  ...pendingTask,
  id: 'task-2',
  article_id: 'art-2',
  article_title: '已驳回文章标题',
  status: 'rejected',
}

beforeEach(() => {
  vi.clearAllMocks()
  readSectionMock.mockResolvedValue({ article: { score_enabled: true, ai_compliance_enabled: true, ai_failure_action: 'manual' } })
  adminApi.getArticleReviewReasons.mockResolvedValue([{ label: '内容违规', value: 'violation' }])
  adminApi.getArticleReviewTasks.mockResolvedValue({ list: [pendingTask, rejectedTask], count: 2 })
  adminApi.reviewArticleTask.mockResolvedValue({})
})

describe('文章审核：单卡 6 列零溢出、隐藏已结案禁用按钮与审核抽屉', () => {
  it('合并为单卡 6 列（去掉正文列），并在已驳回行隐藏无意义的禁用通过/驳回按钮', async () => {
    const wrapper = mount(ReviewArticlePage)
    await flushPromises()

    expect(wrapper.findAll('[data-role="admin-card-instance"]')).toHaveLength(1)
    const table = wrapper.get('[data-role="article-review-table"]')
    expect(table.attributes('data-col-count')).toBe('6')
    expect(Number(table.attributes('data-scroll-x'))).toBeLessThanOrEqual(860)
    expect(table.attributes('data-col-keys')).not.toContain('content')

    const closedRow = wrapper.get('[data-role="review-row-rejected"]')
    expect(closedRow.findAll('button').map(b => b.text())).not.toContain('通过')
    expect(closedRow.findAll('button').map(b => b.text())).not.toContain('驳回')
  })

  it('点击标题打开右侧审核抽屉，并可直接从抽屉触发通过审核', async () => {
    const wrapper = mount(ReviewArticlePage)
    await flushPromises()

    const titleBtn = wrapper.get('[data-role="review-row-pending"]').findAll('button').find(b => b.text().includes('待审文章标题'))!
    await titleBtn.trigger('click')
    await flushPromises()

    const drawer = wrapper.get('[data-role="article-review-drawer"]')
    expect(drawer.text()).toContain('待审文章标题')

    await drawer.get('[data-role="drawer-approve"]').trigger('click')
    await flushPromises()
    expect(adminApi.reviewArticleTask).toHaveBeenCalledWith('task-1', { status: 3 })
  })
})
