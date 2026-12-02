import { describe, expect, it } from 'vitest'
import {
  buildChainTimeline,
  buildDeadLetterApiQuery,
  buildDeadLetterRouteQuery,
  buildLogApiQuery,
  buildLogsRouteQuery,
  buildTimePresetRange,
  cdcActionLabel,
  cdcResultLabel,
  cdcResultTagType,
  countActiveAdvancedFilters,
  createEmptyDeadLetterFilters,
  createEmptyLogFilters,
  formatLogTimestamp,
  formatPrettyJson,
  hasFuzzyWindowWarning,
  levelTagType,
  loginTypeLabel,
  normalizeLogKind,
  parseDeadLetterRouteQuery,
  parseLogsRouteQuery,
  parseLogTimestamp,
  statusCodeTagType,
} from '~/utils/logs'

describe('logs utils', () => {
  it('normalizes valid and invalid log kinds', () => {
    expect(normalizeLogKind('runtime')).toBe('runtime')
    expect(normalizeLogKind('ai')).toBe('ai')
    expect(normalizeLogKind('replay')).toBe('replay')
    expect(normalizeLogKind('unknown')).toBe('runtime')
    expect(normalizeLogKind(undefined)).toBe('runtime')
  })

  it('maps level, status code, login type, and cdc labels/tags', () => {
    expect(levelTagType('error')).toBe('error')
    expect(levelTagType('WARN')).toBe('warning')
    expect(levelTagType('info')).toBe('success')
    expect(levelTagType('debug')).toBe('info')
    expect(levelTagType('')).toBe('default')

    expect(statusCodeTagType(200)).toBe('success')
    expect(statusCodeTagType(302)).toBe('info')
    expect(statusCodeTagType(404)).toBe('warning')
    expect(statusCodeTagType(503)).toBe('error')
    expect(statusCodeTagType(0)).toBe('default')

    expect(loginTypeLabel('password')).toBe('密码')
    expect(loginTypeLabel('sms')).toBe('短信验证码')
    expect(loginTypeLabel('custom_sso')).toBe('custom_sso')
    expect(loginTypeLabel('')).toBe('-')

    expect(cdcActionLabel('insert')).toBe('新增')
    expect(cdcActionLabel('dispatch')).toBe('派发')
    expect(cdcActionLabel('custom_op')).toBe('custom_op')
    expect(cdcActionLabel('')).toBe('-')

    expect(cdcResultLabel('dead_letter')).toBe('进死信')
    expect(cdcResultLabel('unknown_res')).toBe('unknown_res')
    expect(cdcResultLabel('')).toBe('-')

    expect(cdcResultTagType('success')).toBe('success')
    expect(cdcResultTagType('failed')).toBe('error')
    expect(cdcResultTagType('dead_letter')).toBe('error')
    expect(cdcResultTagType('retry')).toBe('warning')
    expect(cdcResultTagType('skipped')).toBe('warning')
    expect(cdcResultTagType('unsupported')).toBe('warning')
    expect(cdcResultTagType('other')).toBe('default')
  })

  it('formats and parses log timestamps and builds preset ranges', () => {
    const fixed = new Date(2026, 10, 20, 15, 30, 45)
    expect(formatLogTimestamp(fixed)).toBe('2026-11-20 15:30:45')
    expect(parseLogTimestamp('2026-11-20 15:30:45')).toBe(fixed.getTime())
    expect(parseLogTimestamp('')).toBeNull()
    expect(parseLogTimestamp('not-a-date')).toBeNull()

    expect(buildTimePresetRange('1h', fixed)).toEqual(['2026-11-20 14:30:45', '2026-11-20 15:30:45'])
    expect(buildTimePresetRange('24h', fixed)).toEqual(['2026-11-19 15:30:45', '2026-11-20 15:30:45'])
    expect(buildTimePresetRange('7d', fixed)).toEqual(['2026-11-13 15:30:45', '2026-11-20 15:30:45'])
    expect(buildTimePresetRange('30d', fixed)).toEqual(['2026-10-21 15:30:45', '2026-11-20 15:30:45'])
  })

  it('pretty prints JSON and falls back cleanly on non-JSON or empty input', () => {
    expect(formatPrettyJson('{"a":1,"b":"x"}')).toBe('{\n  "a": 1,\n  "b": "x"\n}')
    expect(formatPrettyJson('plain text')).toBe('plain text')
    expect(formatPrettyJson('   ')).toBe('-')
  })

  it('detects fuzzy time window warnings accurately', () => {
    const base = createEmptyLogFilters()
    expect(hasFuzzyWindowWarning('runtime', base)).toBeNull()

    // Fuzzy key with empty time range is allowed (defaults to recent 7d on backend)
    expect(hasFuzzyWindowWarning('runtime', { ...base, key: 'timeout' })).toBeNull()

    // Half-open bound with fuzzy key warns
    expect(
      hasFuzzyWindowWarning('runtime', { ...base, key: 'timeout', start_at: '2026-11-10 00:00:00' }),
    ).toContain('同时选择')

    // End before start warns
    expect(
      hasFuzzyWindowWarning('runtime', {
        ...base,
        key: 'timeout',
        start_at: '2026-11-20 00:00:00',
        end_at: '2026-11-19 00:00:00',
      }),
    ).toContain('不能早于')

    // 30d window with fuzzy key warns
    expect(
      hasFuzzyWindowWarning('ai', {
        ...base,
        model_like: 'deepseek',
        start_at: '2026-10-01 00:00:00',
        end_at: '2026-10-31 00:00:00',
      }),
    ).toContain('7 天')

    // 30d window with exact-only filters has no warning
    expect(
      hasFuzzyWindowWarning('ai', {
        ...base,
        scene: 'agent_chat',
        start_at: '2026-10-01 00:00:00',
        end_at: '2026-10-31 00:00:00',
      }),
    ).toBeNull()

    // Within 7d with fuzzy key has no warning
    expect(
      hasFuzzyWindowWarning('login', {
        ...base,
        addr: '北京',
        start_at: '2026-11-13 00:00:00',
        end_at: '2026-11-20 00:00:00',
      }),
    ).toBeNull()

    // Invalid timestamp string with fuzzy key returns null gracefully
    expect(
      hasFuzzyWindowWarning('cdc', {
        ...base,
        target_key: 'article:1',
        start_at: 'bad',
        end_at: '2026-11-20 00:00:00',
      }),
    ).toBeNull()
  })

  it('builds kind-specific API queries and counts advanced filters', () => {
    const runtimeFilters = {
      ...createEmptyLogFilters(),
      key: 'panic',
      level: 'error',
      method: 'POST',
      status_class: '5xx',
      status_code: 502,
      ip: '10.0.0.1',
      path: '/api/articles',
      min_latency_ms: 400,
      user_id: '123',
      request_id: 'req-1',
      request_id_prefix: true,
      trace_id: 'tr-1',
      trace_id_prefix: false,
      error_code: 'E500',
      error_message: 'timeout',
      service: 'blogx',
      module: 'article',
      start_at: '2026-11-19 00:00:00',
      end_at: '2026-11-20 00:00:00',
    }
    const runtimeQuery = buildLogApiQuery('runtime', runtimeFilters, 2, 50)
    expect(runtimeQuery).toMatchObject({
      page: 2,
      limit: 50,
      key: 'panic',
      level: 'error',
      method: 'POST',
      status_class: '5xx',
      status_code: 502,
      ip: '10.0.0.1',
      path: '/api/articles',
      min_latency_ms: 400,
      user_id: '123',
      request_id: 'req-1',
      request_id_prefix: true,
      trace_id: 'tr-1',
      error_code: 'E500',
      error_message: 'timeout',
      service: 'blogx',
      module: 'article',
    })
    expect(runtimeQuery.trace_id_prefix).toBeUndefined()
    expect(countActiveAdvancedFilters('runtime', runtimeFilters)).toBeGreaterThanOrEqual(8)

    const actionQuery = buildLogApiQuery(
      'action',
      {
        ...createEmptyLogFilters(),
        key: 'del',
        level: 'warn',
        method: 'DELETE',
        success: 'false',
        action_name_like: 'delete',
        target_type: 'article',
        target_id: '42',
        user_id: '9',
        ip: '127.0.0.1',
        path: '/api/articles',
      },
      1,
      20,
    )
    expect(actionQuery).toMatchObject({
      key: 'del',
      level: 'warn',
      method: 'DELETE',
      success: false,
      action_name_like: 'delete',
      target_type: 'article',
      target_id: '42',
      user_id: '9',
      ip: '127.0.0.1',
      path: '/api/articles',
    })
    expect(countActiveAdvancedFilters('action', { ...createEmptyLogFilters(), ip: '1.1.1.1', target_id: '9' })).toBe(2)

    const loginQuery = buildLogApiQuery(
      'login',
      {
        ...createEmptyLogFilters(),
        key: 'alice',
        login_type: 'password',
        event_name: 'login_failed',
        success: 'true',
        level: 'info',
        username: 'alice',
        ip: '1.2.3.4',
        addr: '上海',
      },
      1,
      20,
    )
    expect(loginQuery).toMatchObject({
      key: 'alice',
      login_type: 'password',
      event_name: 'login_failed',
      success: true,
      level: 'info',
      username: 'alice',
      ip: '1.2.3.4',
      addr: '上海',
    })
    expect(countActiveAdvancedFilters('login', { ...createEmptyLogFilters(), addr: '上海', event_name: 'login_failed' })).toBe(2)

    const cdcQuery = buildLogApiQuery(
      'cdc',
      {
        ...createEmptyLogFilters(),
        key: 'sync',
        stream: 'es_projection',
        result: 'failed',
        level: 'error',
        source_table: 'article_models',
        action: 'update',
        target_key: 'article:1',
        cdc_job_id: 'job-',
        cdc_job_id_prefix: true,
      },
      1,
      20,
    )
    expect(cdcQuery).toMatchObject({
      key: 'sync',
      stream: 'es_projection',
      result: 'failed',
      level: 'error',
      source_table: 'article_models',
      action: 'update',
      target_key: 'article:1',
      cdc_job_id: 'job-',
      cdc_job_id_prefix: true,
    })
    expect(countActiveAdvancedFilters('replay', { ...createEmptyLogFilters(), cdc_job_id: 'job-1' })).toBe(1)

    const aiQuery = buildLogApiQuery(
      'ai',
      {
        ...createEmptyLogFilters(),
        key: 'chat',
        scene: 'agent_chat',
        vendor: 'deepseek',
        model_like: 'deepseek-chat',
        success: 'true',
        ai_stream: 'true',
        min_latency_ms: 800,
        user_id: '7',
        request_id: 'req-ai',
        trace_id: 'tr-ai',
        trace_id_prefix: true,
        error_code: 'RATE_LIMIT',
        error_message: '429',
      },
      1,
      20,
    )
    expect(aiQuery).toMatchObject({
      key: 'chat',
      scene: 'agent_chat',
      vendor: 'deepseek',
      model_like: 'deepseek-chat',
      success: true,
      stream: true,
      min_latency_ms: 800,
      user_id: '7',
      request_id: 'req-ai',
      trace_id: 'tr-ai',
      trace_id_prefix: true,
      error_code: 'RATE_LIMIT',
      error_message: '429',
    })
    expect(countActiveAdvancedFilters('ai', { ...createEmptyLogFilters(), ai_stream: 'false', min_latency_ms: 500 })).toBe(2)
  })

  it('round-trips log route query params cleanly', () => {
    const filters = {
      ...createEmptyLogFilters(),
      key: 'err',
      event_name: 'login_blocked',
      status_class: '5xx',
      status_code: 500,
      min_latency_ms: 250,
      request_id: 'req-77',
      request_id_prefix: true,
      cdc_job_id: 'job-9',
      cdc_job_id_prefix: true,
    }
    const query = buildLogsRouteQuery('replay', 3, 50, filters)
    expect(query).toMatchObject({
      kind: 'replay',
      page: '3',
      limit: '50',
      key: 'err',
      event_name: 'login_blocked',
      cdc_job_id: 'job-9',
      cdc_job_id_prefix: '1',
    })

    const parsed = parseLogsRouteQuery({
      ...query,
      status_code: '500',
      min_latency_ms: '250',
      request_id: 'req-77',
      request_id_prefix: '1',
    })
    expect(parsed.kind).toBe('replay')
    expect(parsed.page).toBe(3)
    expect(parsed.limit).toBe(50)
    expect(parsed.filters.key).toBe('err')
    expect(parsed.filters.event_name).toBe('login_blocked')
    expect(parsed.filters.status_code).toBe(500)
    expect(parsed.filters.min_latency_ms).toBe(250)
    expect(parsed.filters.request_id_prefix).toBe(true)
    expect(parsed.filters.cdc_job_id_prefix).toBe(true)

    // Invalid page/limit values fall back safely
    const fallback = parseLogsRouteQuery({ page: 'abc', limit: '999', status_code: '-5' })
    expect(fallback.page).toBe(1)
    expect(fallback.limit).toBe(20)
    expect(fallback.filters.status_code).toBeNull()
  })

  it('builds and parses dead-letter API and route queries', () => {
    const filters = {
      ...createEmptyDeadLetterFilters(),
      key: 'timeout',
      stream: 'es_projection',
      status: 'pending',
      source_table: 'article_models',
      action: 'update',
      error_code: 'ES_500',
      cdc_job_id: 'proj-1',
      start_at: '2026-11-19 00:00:00',
      end_at: '2026-11-20 00:00:00',
    }
    const apiQuery = buildDeadLetterApiQuery(filters, 2, 50)
    expect(apiQuery).toEqual({
      page: 2,
      limit: 50,
      key: 'timeout',
      stream: 'es_projection',
      status: 'pending',
      source_table: 'article_models',
      action: 'update',
      error_code: 'ES_500',
      cdc_job_id: 'proj-1',
      start_at: '2026-11-19 00:00:00',
      end_at: '2026-11-20 00:00:00',
    })

    const routeQuery = buildDeadLetterRouteQuery(2, 50, filters)
    const parsed = parseDeadLetterRouteQuery(routeQuery)
    expect(parsed).toEqual({ page: 2, limit: 50, filters })

    expect(buildDeadLetterRouteQuery(1, 20, createEmptyDeadLetterFilters())).toEqual({})
  })

  it('merges and chronologically sorts cross-table chain timeline events', () => {
    const timeline = buildChainTimeline({
      runtime_logs: [
        {
          event_id: '1',
          ts: '2026-11-20 10:00:01',
          level: 'info',
          method: 'POST',
          path: '/api/articles',
          status_code: 200,
          latency_ms: 42,
          message: 'request handled',
          error_message: '',
        },
      ],
      action_logs: [
        {
          event_id: '2',
          ts: '2026-11-20 10:00:02',
          level: 'info',
          action_name: 'article.create',
          target_type: 'article',
          target_id: '42',
          success: 1,
          message: 'created article',
          error_message: '',
        },
      ],
      login_logs: [
        {
          event_id: '3',
          ts: '2026-11-20 09:59:58',
          level: 'warn',
          username: 'alice',
          login_type: 'password',
          success: 0,
          reason: 'wrong password',
          message: 'login failed',
        },
      ],
      cdc_logs: [
        {
          event_id: '4',
          ts: '2026-11-20 10:00:03',
          level: 'error',
          stream: 'es_projection',
          source_table: 'article_models',
          action: 'update',
          result: 'dead_letter',
          message: 'es write failed',
          error_message: 'timeout',
        },
      ],
      replay_logs: [
        {
          event_id: '5',
          ts: '2026-11-20 10:05:00',
          level: 'info',
          stream: 'es_projection',
          source_table: 'article_models',
          result: 'success',
          message: 'replayed ok',
          error_message: '',
        },
      ],
      dlq: [
        {
          id: '6',
          created_at: '2026-11-20 10:00:04',
          updated_at: '2026-11-20 10:05:00',
          stream: 'es_projection',
          source_table: 'article_models',
          action: 'update',
          status: 'resolved',
          error_code: 'ES_TIMEOUT',
          error_msg: 'timeout',
        },
      ],
    } as never)

    expect(timeline.map((item) => item.source)).toEqual(['login', 'runtime', 'action', 'cdc', 'dlq', 'replay'])
    expect(timeline[0]?.statusType).toBe('error')
    expect(timeline[4]?.statusTag).toBe('已解决')
    expect(timeline[5]?.statusTag).toBe('成功')

    // Empty and sparse fallback records cover default/failed/pending branches cleanly
    expect(buildChainTimeline({})).toEqual([])
    const sparse = buildChainTimeline({
      runtime_logs: [{ event_id: '10', ts: '2026-11-20 10:00:00' }],
      action_logs: [{ event_id: '11', ts: '2026-11-20 10:00:01', success: 0 }],
      login_logs: [{ event_id: '12', ts: '2026-11-20 10:00:02', success: 1 }],
      cdc_logs: [{ event_id: '13', ts: '2026-11-20 10:00:03' }],
      replay_logs: [{ event_id: '14', ts: '2026-11-20 10:00:04' }],
      dlq: [{ id: '15', updated_at: '2026-11-20 10:00:05', status: 'pending' }],
    } as never)
    expect(sparse).toHaveLength(6)
    expect(sparse[0]?.summary).toBe('运行日志')
    expect(sparse[0]?.statusTag).toBe('-')
    expect(sparse[1]?.statusTag).toBe('失败')
    expect(sparse[2]?.statusTag).toBe('成功')
    expect(sparse[5]?.statusTag).toBe('待处理')
  })

  it('handles route query defaults and edge values for logs and dead-letters', () => {
    expect(buildLogsRouteQuery('runtime', 1, 20, createEmptyLogFilters())).toEqual({ kind: 'runtime' })
    const withTracePrefix = buildLogsRouteQuery('runtime', 1, 20, {
      ...createEmptyLogFilters(),
      trace_id: 'tr-1',
      trace_id_prefix: true,
    })
    expect(withTracePrefix.trace_id_prefix).toBe('1')
    expect(parseDeadLetterRouteQuery({ page: '0', limit: '999', key: '  ' })).toEqual({
      page: 1,
      limit: 20,
      filters: createEmptyDeadLetterFilters(),
    })
  })
})
