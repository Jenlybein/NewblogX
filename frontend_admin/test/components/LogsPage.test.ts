import { flushPromises, mount } from '@vue/test-utils'
import { NSelect } from 'naive-ui'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'

import LogsPage from '~/pages/logs/index.vue'
import { SCENE_LABELS } from '~/utils/aiTokens'

const { messageMock, routeMock, routerMock, adminApi } = vi.hoisted(() => ({
  messageMock: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  routeMock: { query: {} as Record<string, string> },
  routerMock: { replace: vi.fn(), push: vi.fn() },
  adminApi: {
    getLogs: vi.fn(),
    getLogDetail: vi.fn(),
    getLogChain: vi.fn(),
  },
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeMock,
  useRouter: () => routerMock,
}))

vi.mock('~/services/admin', () => adminApi)

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  return { ...actual, useMessage: () => messageMock }
})

function mountLogsPage() {
  return mount(LogsPage, {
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
  adminApi.getLogs.mockResolvedValue({
    list: [
      {
        event_id: '1001',
        ts: '2026-11-20 12:00:00',
        level: 'error',
        method: 'POST',
        path: '/api/articles',
        status_code: 500,
        latency_ms: 420,
        message: 'write failed',
        error_message: 'timeout',
        request_id: 'req-abc',
        trace_id: 'tr-xyz',
      },
    ],
    count: 42,
  })
  adminApi.getLogDetail.mockResolvedValue({
    event_id: '1001',
    ts: '2026-11-20 12:00:00',
    level: 'error',
    service: 'blogx',
    host: 'node-1',
    method: 'POST',
    path: '/api/articles',
    status_code: 500,
    latency_ms: 420,
    message: 'write failed',
    error_code: 'DB_TIMEOUT',
    error_message: 'timeout',
    error_stack: 'goroutine 1: panic stack line',
    extra_json: '{"attempt":3}',
    request_id: 'req-abc',
    trace_id: 'tr-xyz',
  })
  adminApi.getLogChain.mockResolvedValue({
    runtime_logs: [
      {
        event_id: '1001',
        ts: '2026-11-20 12:00:00',
        level: 'error',
        method: 'POST',
        path: '/api/articles',
        status_code: 500,
        latency_ms: 420,
        message: 'write failed',
      },
    ],
    action_logs: [
      {
        event_id: '1002',
        ts: '2026-11-20 12:00:01',
        level: 'warn',
        action_name: 'article.create',
        target_type: 'article',
        target_id: '88',
        success: 0,
        message: 'audit recorded',
      },
    ],
    login_logs: [],
    cdc_logs: [],
    replay_logs: [],
    dlq: [],
  })
})

describe('日志中心 /logs', () => {
  it('渲染全部 6 个可见且可点击的日志类型标签，避免 NTabPane 空白回归', async () => {
    const wrapper = mountLogsPage()
    await flushPromises()

    const tabs = wrapper.findAll('.n-tabs-tab')
    expect(tabs).toHaveLength(6)
    const labels = tabs.map((tab) => tab.text().trim())
    expect(labels).toEqual(['运行日志', '审计日志', '登录日志', 'CDC 事件', '回放日志', 'AI 调用'])
  })

  it('执行真实服务端搜索并将条件与标签切换同步到 URL', async () => {
    const wrapper = mountLogsPage()
    await flushPromises()

    expect(adminApi.getLogs).toHaveBeenCalledWith('runtime', expect.objectContaining({ page: 1, limit: 20 }))
    expect(wrapper.text()).toContain('共 42 条')

    const keyInput = wrapper.get('[data-role="log-key-input"] input')
    await keyInput.setValue('timeout')
    await wrapper.get('[data-role="log-search-submit"]').trigger('click')
    await flushPromises()

    expect(adminApi.getLogs).toHaveBeenLastCalledWith(
      'runtime',
      expect.objectContaining({ key: 'timeout', page: 1, limit: 20 }),
    )
    expect(routerMock.replace).toHaveBeenCalledWith({
      query: expect.objectContaining({ kind: 'runtime', key: 'timeout' }),
    })

    // Click the AI tab (index 5)
    const tabs = wrapper.findAll('.n-tabs-tab')
    await tabs[5]!.trigger('click')
    await flushPromises()

    expect(adminApi.getLogs).toHaveBeenLastCalledWith('ai', expect.objectContaining({ page: 1, limit: 20 }))
    expect(routerMock.replace).toHaveBeenLastCalledWith({
      query: expect.objectContaining({ kind: 'ai' }),
    })

    // Switch to Login tab (index 2) and filter by event_name
    await tabs[2]!.trigger('click')
    await flushPromises()
    await wrapper.get('[data-role="log-advanced-toggle"]').trigger('click')
    const eventInput = wrapper.get('[data-role="log-login-event-name"] input')
    await eventInput.setValue('login_failed')
    await wrapper.get('[data-role="log-search-submit"]').trigger('click')
    await flushPromises()

    expect(adminApi.getLogs).toHaveBeenLastCalledWith(
      'login',
      expect.objectContaining({ event_name: 'login_failed', page: 1, limit: 20 }),
    )
    expect(routerMock.replace).toHaveBeenLastCalledWith({
      query: expect.objectContaining({ kind: 'login', event_name: 'login_failed' }),
    })
  })

  it('点击行详情打开抽屉加载完整堆栈与 JSON，并可一键查询跨表全链路', async () => {
    const wrapper = mountLogsPage()
    await flushPromises()

    await wrapper.get('[data-role="log-detail-btn"]').trigger('click')
    await flushPromises()

    expect(adminApi.getLogDetail).toHaveBeenCalledWith('runtime', '1001')
    expect(wrapper.text()).toContain('goroutine 1: panic stack line')
    expect(wrapper.text()).toContain('"attempt": 3')
    expect(wrapper.text()).toContain('req-abc')

    await wrapper.get('[data-role="log-chain-btn"]').trigger('click')
    await flushPromises()

    expect(adminApi.getLogChain).toHaveBeenCalledWith(
      expect.objectContaining({ request_id: 'req-abc', trace_id: 'tr-xyz' }),
    )
    expect(wrapper.text()).toContain('article.create')
    expect(wrapper.text()).toContain('审计日志')
  })

  it('AI 调用场景下拉关闭虚拟滚动并完整暴露全部 11 个场景（含 agent_dom 页面操控）', async () => {
    routeMock.query = reactive({ kind: 'ai' })
    const wrapper = mountLogsPage()
    await flushPromises()

    const sceneSelect = wrapper
      .findAllComponents(NSelect)
      .find((select) => select.props('placeholder') === '场景')
    expect(sceneSelect).toBeDefined()

    const options = (sceneSelect!.props('options') ?? []) as { label: string; value: string }[]
    expect(options).toHaveLength(Object.keys(SCENE_LABELS).length)
    expect(options).toHaveLength(11)
    expect(options).toContainEqual({ value: 'agent_dom', label: '页面操控' })
    expect(sceneSelect!.props('virtualScroll')).toBe(false)

    // 选择 agent_dom 后按该场景查询并同步到 URL
    sceneSelect!.vm.$emit('update:value', 'agent_dom')
    await flushPromises()

    expect(adminApi.getLogs).toHaveBeenLastCalledWith(
      'ai',
      expect.objectContaining({ scene: 'agent_dom', page: 1, limit: 20 }),
    )
    expect(routerMock.replace).toHaveBeenLastCalledWith({
      query: expect.objectContaining({ kind: 'ai', scene: 'agent_dom' }),
    })
  })
})
