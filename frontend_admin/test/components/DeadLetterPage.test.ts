import { flushPromises, mount } from '@vue/test-utils'
import { NDataTable } from 'naive-ui'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'

import DeadLetterPage from '~/pages/logs/dead-letter.vue'

const { messageMock, dialogMock, routeMock, routerMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  dialogMock: { warning: vi.fn(), error: vi.fn(), success: vi.fn(), info: vi.fn() },
  routeMock: { query: {} as Record<string, string> },
  routerMock: { replace: vi.fn(), push: vi.fn() },
  adminApi: {
    getDeadLetters: vi.fn(),
    getDeadLetterDetail: vi.fn(),
    replayDeadLetters: vi.fn(),
    deleteDeadLetters: vi.fn(),
  },
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeMock,
  useRouter: () => routerMock,
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock, useDialog: () => dialogMock }
})

function mountPage() {
  return mount(DeadLetterPage, {
    global: {
      stubs: {
        teleport: true,
        AdminInfoTip: true,
      },
    },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  routeMock.query = reactive({})
  routerMock.replace.mockImplementation(async ({ query }: { query: Record<string, string> }) => {
    for (const key of Object.keys(routeMock.query)) {
      Reflect.deleteProperty(routeMock.query, key)
    }
    Object.assign(routeMock.query, query)
  })
  adminApi.getDeadLetters.mockResolvedValue({
    list: [
      {
        id: '101',
        stream: 'es_projection',
        cdc_job_id: 'job-pending-1',
        source_table: 'article_models',
        action: 'update',
        target_key: 'article:101',
        retry_count: 3,
        status: 'pending',
        error_code: 'ES_TIMEOUT',
        error_msg: 'timeout',
        created_at: '2026-11-20T10:00:00Z',
        updated_at: '2026-11-20T10:05:00Z',
      },
      {
        id: '102',
        stream: 'outbox_relay',
        cdc_job_id: 'job-resolved-2',
        source_table: 'outbox_event_models',
        action: 'dispatch',
        target_key: 'notif:102',
        retry_count: 1,
        status: 'resolved',
        error_code: 'WEBHOOK_500',
        error_msg: 'recovered',
        created_at: '2026-11-19T10:00:00Z',
        updated_at: '2026-11-20T09:00:00Z',
      },
    ],
    count: 2,
  })
  adminApi.getDeadLetterDetail.mockResolvedValue({
    id: '101',
    stream: 'es_projection',
    cdc_job_id: 'job-pending-1',
    source_table: 'article_models',
    action: 'update',
    target_key: 'article:101',
    payload_json: '{"article_id":"101","op":"reindex"}',
    retry_count: 3,
    status: 'pending',
    error_code: 'ES_TIMEOUT',
    error_msg: 'timeout',
    created_at: '2026-11-20T10:00:00Z',
    updated_at: '2026-11-20T10:05:00Z',
  })
  adminApi.deleteDeadLetters.mockResolvedValue({ deleted: 1 })
  adminApi.replayDeadLetters.mockResolvedValue({ list: [{ id: '101', result: 'success', message: '' }], count: 1 })
})

describe('同步死信 /logs/dead-letter', () => {
  it('支持关键词服务端检索、URL 同步，并展示动作与目标键且不出现重复刷新按钮', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('article:101')
    expect(wrapper.text()).toContain('更新')
    expect(wrapper.text()).not.toContain('刷新')

    await wrapper.get('[data-role="dlq-key-input"] input').setValue('ES_TIMEOUT')
    await wrapper.get('[data-role="dlq-search-submit"]').trigger('click')
    await flushPromises()

    expect(adminApi.getDeadLetters).toHaveBeenLastCalledWith(
      expect.objectContaining({ key: 'ES_TIMEOUT', page: 1, limit: 20 }),
    )
    expect(routerMock.replace).toHaveBeenCalledWith({
      query: expect.objectContaining({ key: 'ES_TIMEOUT' }),
    })
  })

  it('允许勾选已解决记录进行批量删除，并可打开详情抽屉查看 payload_json 及跳转回放日志', async () => {
    const wrapper = mountPage()
    await flushPromises()

    // No checkbox row should be disabled (resolved rows are selectable for batch deletion)
    const checkboxes = wrapper.findAll('.n-checkbox')
    expect(checkboxes.length).toBeGreaterThanOrEqual(3)
    expect(checkboxes.every((box) => !box.classes().includes('n-checkbox--disabled'))).toBe(true)

    // Open detail drawer for first row
    await wrapper.get('[data-role="dead-letter-detail-101"]').trigger('click')
    await flushPromises()

    expect(adminApi.getDeadLetterDetail).toHaveBeenCalledWith('101')
    expect(wrapper.text()).toContain('"article_id": "101"')
    expect(wrapper.text()).toContain('"op": "reindex"')

    // Jump to replay logs filtered by cdc_job_id
    await wrapper.get('[data-role="dead-letter-jump-replay"]').trigger('click')
    expect(routerMock.push).toHaveBeenCalledWith({
      path: '/logs',
      query: { kind: 'replay', cdc_job_id: 'job-pending-1' },
    })
  })

  it('在 1280×800 视口下表格总宽与 scroll-x 收敛在 920px 以内，操作列完整渲染详情/回放/删除', async () => {
    const wrapper = mountPage()
    await flushPromises()

    const table = wrapper.getComponent(NDataTable)
    const scrollX = Number(table.props('scrollX'))
    expect(Number.isFinite(scrollX)).toBe(true)
    expect(scrollX).toBeGreaterThan(0)
    expect(scrollX).toBeLessThanOrEqual(920)

    const columns = (table.props('columns') ?? []) as { width?: number; minWidth?: number }[]
    const totalColumnWidth = columns.reduce((sum, col) => sum + Number(col.width ?? col.minWidth ?? 0), 0)
    expect(totalColumnWidth).toBeLessThanOrEqual(910)

    expect(wrapper.get('[data-role="dead-letter-detail-101"]').text().trim()).toBe('详情')
    expect(wrapper.get('[data-role="dead-letter-replay-link-101"]').text().trim()).toBe('回放')
    expect(wrapper.get('[data-role="dead-letter-delete-101"]').text().trim()).toBe('删除')
  })
})
