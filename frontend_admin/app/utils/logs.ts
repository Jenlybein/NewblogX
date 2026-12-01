import { deadLetterStatusLabel, replayResultLabel, streamLabel } from '~/utils/deadLetters'

export type LogKind = 'runtime' | 'action' | 'login' | 'cdc' | 'replay' | 'ai'
export type TimePreset = '1h' | '24h' | '7d' | '30d'
export type TagType = 'success' | 'error' | 'warning' | 'info' | 'default'

export const LOG_KINDS: readonly LogKind[] = ['runtime', 'action', 'login', 'cdc', 'replay', 'ai']
export const PAGE_SIZE_OPTIONS = [20, 50, 100] as const

export const LOG_KIND_OPTIONS: { label: string; value: LogKind; hint: string }[] = [
  { label: '运行日志', value: 'runtime', hint: '接口调用运行日志：状态码、耗时、路径与错误栈。' },
  { label: '审计日志', value: 'action', hint: '写操作审计留痕：操作人、动作、目标对象及请求/响应体。' },
  { label: '登录日志', value: 'login', hint: '账号登录事件：方式、结果、IP/归属地与失败原因。' },
  { label: 'CDC 事件', value: 'cdc', hint: 'MySQL → 搜索与领域事件的异步同步记录。' },
  { label: '回放日志', value: 'replay', hint: '死信人工重投的时间线，记录成功、失败、跳过与不支持原因。' },
  { label: 'AI 调用', value: 'ai', hint: '模型调用明细：场景、供应商、模型、Token 用量与耗时。' },
]

export const TIME_PRESET_OPTIONS: { label: string; value: TimePreset }[] = [
  { label: '近 1 小时', value: '1h' },
  { label: '近 24 小时', value: '24h' },
  { label: '近 7 天', value: '7d' },
  { label: '近 30 天', value: '30d' },
]

export const LEVEL_OPTIONS = [
  { label: 'DEBUG', value: 'debug' },
  { label: 'INFO', value: 'info' },
  { label: 'WARN', value: 'warn' },
  { label: 'ERROR', value: 'error' },
]

export const HTTP_METHOD_OPTIONS = [
  { label: 'GET', value: 'GET' },
  { label: 'POST', value: 'POST' },
  { label: 'PUT', value: 'PUT' },
  { label: 'PATCH', value: 'PATCH' },
  { label: 'DELETE', value: 'DELETE' },
]

export const STATUS_CLASS_OPTIONS = [
  { label: '2xx 成功', value: '2xx' },
  { label: '3xx 重定向', value: '3xx' },
  { label: '4xx 客户端错误', value: '4xx' },
  { label: '5xx 服务端错误', value: '5xx' },
]

export const LOGIN_TYPE_OPTIONS = [
  { label: '密码', value: 'password' },
  { label: '邮箱验证码', value: 'email' },
  { label: '短信验证码', value: 'sms' },
  { label: 'QQ 登录', value: 'qq' },
  { label: '第三方登录', value: 'oauth' },
]

export const CDC_STREAM_OPTIONS = [
  { label: streamLabel('es_projection'), value: 'es_projection' },
  { label: streamLabel('outbox_relay'), value: 'outbox_relay' },
  { label: streamLabel('image_ref_river'), value: 'image_ref_river' },
  { label: streamLabel('es_river'), value: 'es_river' },
]

export const CDC_ACTION_OPTIONS = [
  { label: '新增', value: 'insert' },
  { label: '更新', value: 'update' },
  { label: '删除', value: 'delete' },
  { label: '派发', value: 'dispatch' },
]

export const CDC_RESULT_OPTIONS = [
  { label: '成功', value: 'success' },
  { label: '失败', value: 'failed' },
  { label: '重试', value: 'retry' },
  { label: '进死信', value: 'dead_letter' },
]

export const REPLAY_RESULT_OPTIONS = [
  { label: '成功', value: 'success' },
  { label: '失败', value: 'failed' },
  { label: '跳过', value: 'skipped' },
  { label: '不支持重投', value: 'unsupported' },
]

export const SUCCESS_OPTIONS = [
  { label: '成功', value: 'true' },
  { label: '失败', value: 'false' },
]

export const STREAM_BOOL_OPTIONS = [
  { label: '流式', value: 'true' },
  { label: '非流式', value: 'false' },
]

const LOGIN_TYPE_LABELS: Record<string, string> = {
  password: '密码',
  email: '邮箱验证码',
  sms: '短信验证码',
  qq: 'QQ 登录',
  oauth: '第三方登录',
}

const CDC_ACTION_LABELS: Record<string, string> = {
  insert: '新增',
  update: '更新',
  delete: '删除',
  dispatch: '派发',
}

const CDC_RESULT_LABELS: Record<string, string> = {
  success: '成功',
  failed: '失败',
  retry: '重试',
  dead_letter: '进死信',
  skipped: '跳过',
  unsupported: '不支持重投',
}

const SEVEN_DAYS_MS = 7 * 24 * 60 * 60 * 1000

const PRESET_MS: Record<TimePreset, number> = {
  '1h': 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': SEVEN_DAYS_MS,
  '30d': 30 * 24 * 60 * 60 * 1000,
}

export interface LogFilterState {
  key: string
  start_at: string
  end_at: string
  level: string
  method: string
  status_class: string
  status_code: number | null
  path: string
  ip: string
  addr: string
  user_id: string
  username: string
  login_type: string
  action_name: string
  action_name_like: string
  target_type: string
  target_id: string
  stream: string
  ai_stream: string
  source_table: string
  action: string
  target_key: string
  result: string
  cdc_job_id: string
  cdc_job_id_prefix: boolean
  scene: string
  vendor: string
  model_like: string
  success: string
  min_latency_ms: number | null
  request_id: string
  request_id_prefix: boolean
  trace_id: string
  trace_id_prefix: boolean
  error_code: string
  error_message: string
  service: string
  module: string
}

export interface DeadLetterFilterState {
  key: string
  stream: string
  status: string
  source_table: string
  action: string
  error_code: string
  cdc_job_id: string
  start_at: string
  end_at: string
}

export interface ChainTimelineItem {
  id: string
  source: 'runtime' | 'action' | 'login' | 'cdc' | 'replay' | 'dlq'
  sourceLabel: string
  ts: string
  level: string
  summary: string
  detail: string
  statusTag: string
  statusType: TagType
}

export interface ChainResponseLike {
  runtime_logs?: Record<string, unknown>[]
  action_logs?: Record<string, unknown>[]
  login_logs?: Record<string, unknown>[]
  cdc_logs?: Record<string, unknown>[]
  replay_logs?: Record<string, unknown>[]
  dlq?: Record<string, unknown>[]
}

function pickLabel(dict: Record<string, string>, raw: string): string {
  const key = String(raw ?? '').trim()
  if (!key) return '-'
  return dict[key] ?? key
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

export function normalizeLogKind(raw: unknown): LogKind {
  const value = String(raw ?? '').trim() as LogKind
  return LOG_KINDS.includes(value) ? value : 'runtime'
}

export function levelTagType(level: string): TagType {
  switch (String(level || '').trim().toLowerCase()) {
    case 'error':
      return 'error'
    case 'warn':
      return 'warning'
    case 'info':
      return 'success'
    case 'debug':
      return 'info'
    default:
      return 'default'
  }
}

export function statusCodeTagType(code: number): TagType {
  if (code >= 500) return 'error'
  if (code >= 400) return 'warning'
  if (code >= 300) return 'info'
  if (code >= 200) return 'success'
  return 'default'
}

export function loginTypeLabel(value: string): string {
  return pickLabel(LOGIN_TYPE_LABELS, value)
}

export function cdcActionLabel(value: string): string {
  return pickLabel(CDC_ACTION_LABELS, value)
}

export function cdcResultLabel(value: string): string {
  return pickLabel(CDC_RESULT_LABELS, value)
}

export function cdcResultTagType(value: string): TagType {
  switch (String(value || '').trim().toLowerCase()) {
    case 'success':
      return 'success'
    case 'failed':
    case 'dead_letter':
      return 'error'
    case 'retry':
    case 'skipped':
    case 'unsupported':
      return 'warning'
    default:
      return 'default'
  }
}

export function formatLogTimestamp(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
}

export function parseLogTimestamp(value: string): number | null {
  const trimmed = String(value ?? '').trim()
  const match = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})$/.exec(trimmed)
  if (!match) return null
  const [, y, m, d, hh, mm, ss] = match
  return new Date(Number(y), Number(m) - 1, Number(d), Number(hh), Number(mm), Number(ss)).getTime()
}

export function buildTimePresetRange(preset: TimePreset, now = new Date()): [string, string] {
  const end = new Date(now.getTime())
  const start = new Date(now.getTime() - PRESET_MS[preset])
  return [formatLogTimestamp(start), formatLogTimestamp(end)]
}

export function formatPrettyJson(raw: string): string {
  const trimmed = String(raw ?? '').trim()
  if (!trimmed) return '-'
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2)
  } catch {
    return trimmed
  }
}

export function createEmptyLogFilters(): LogFilterState {
  return {
    key: '',
    start_at: '',
    end_at: '',
    level: '',
    method: '',
    status_class: '',
    status_code: null,
    path: '',
    ip: '',
    addr: '',
    user_id: '',
    username: '',
    login_type: '',
    action_name: '',
    action_name_like: '',
    target_type: '',
    target_id: '',
    stream: '',
    ai_stream: '',
    source_table: '',
    action: '',
    target_key: '',
    result: '',
    cdc_job_id: '',
    cdc_job_id_prefix: false,
    scene: '',
    vendor: '',
    model_like: '',
    success: '',
    min_latency_ms: null,
    request_id: '',
    request_id_prefix: false,
    trace_id: '',
    trace_id_prefix: false,
    error_code: '',
    error_message: '',
    service: '',
    module: '',
  }
}

const FUZZY_FIELDS_BY_KIND: Record<LogKind, (keyof LogFilterState)[]> = {
  runtime: ['key', 'path', 'module', 'error_message'],
  action: ['key', 'action_name_like', 'target_id', 'path', 'module', 'error_message'],
  login: ['key', 'username', 'addr', 'module', 'error_message'],
  cdc: ['key', 'target_key', 'module', 'error_message'],
  replay: ['key', 'target_key', 'module', 'error_message'],
  ai: ['key', 'model_like', 'error_message'],
}

const ADVANCED_FIELDS_BY_KIND: Record<LogKind, (keyof LogFilterState)[]> = {
  runtime: ['status_code', 'path', 'ip', 'min_latency_ms', 'user_id', 'request_id', 'trace_id', 'error_code', 'error_message', 'service', 'module'],
  action: ['level', 'action_name_like', 'target_type', 'target_id', 'path', 'user_id', 'ip', 'request_id', 'trace_id', 'error_code', 'error_message'],
  login: ['level', 'username', 'ip', 'addr', 'user_id', 'request_id', 'trace_id', 'error_code', 'error_message'],
  cdc: ['level', 'source_table', 'action', 'target_key', 'cdc_job_id', 'request_id', 'trace_id', 'error_code', 'error_message'],
  replay: ['level', 'source_table', 'action', 'target_key', 'cdc_job_id', 'request_id', 'trace_id', 'error_code', 'error_message'],
  ai: ['vendor', 'model_like', 'ai_stream', 'min_latency_ms', 'user_id', 'request_id', 'trace_id', 'error_code', 'error_message'],
}

function isNonEmptyFilterValue(value: unknown): boolean {
  if (typeof value === 'number') return Number.isFinite(value) && value > 0
  return String(value ?? '').trim() !== ''
}

export function countActiveAdvancedFilters(kind: LogKind, filters: LogFilterState): number {
  return ADVANCED_FIELDS_BY_KIND[kind].filter((field) => isNonEmptyFilterValue(filters[field])).length
}

export function hasFuzzyWindowWarning(kind: LogKind, filters: LogFilterState): string | null {
  const hasFuzzy = FUZZY_FIELDS_BY_KIND[kind].some((field) => String(filters[field] ?? '').trim() !== '')
  if (!hasFuzzy) return null

  const start = filters.start_at.trim()
  const end = filters.end_at.trim()
  if (!start && !end) return null
  if (!start || !end) {
    return '模糊检索需同时选择开始和结束时间，或清空时间范围以默认检索近 7 天。'
  }
  const startMs = parseLogTimestamp(start)
  const endMs = parseLogTimestamp(end)
  if (startMs === null || endMs === null) return null
  if (endMs < startMs) return '结束时间不能早于开始时间。'
  if (endMs - startMs > SEVEN_DAYS_MS) {
    return '模糊检索时间跨度超过 7 天，请缩小时间范围或清空关键词等模糊条件。'
  }
  return null
}

function setStr(target: Record<string, unknown>, key: string, value: string) {
  const trimmed = value.trim()
  if (trimmed) target[key] = trimmed
}

function setPositiveInt(target: Record<string, unknown>, key: string, value: number | null) {
  if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
    target[key] = Math.trunc(value)
  }
}

function setBoolStr(target: Record<string, unknown>, key: string, value: string) {
  if (value === 'true') target[key] = true
  else if (value === 'false') target[key] = false
}

function setIdWithPrefix(target: Record<string, unknown>, key: string, value: string, prefix: boolean) {
  const trimmed = value.trim()
  if (!trimmed) return
  target[key] = trimmed
  if (prefix) target[`${key}_prefix`] = true
}

export function buildLogApiQuery(
  kind: LogKind,
  filters: LogFilterState,
  page: number,
  limit: number,
): Record<string, unknown> {
  const q: Record<string, unknown> = { page, limit }
  setStr(q, 'key', filters.key)
  setStr(q, 'start_at', filters.start_at)
  setStr(q, 'end_at', filters.end_at)
  setIdWithPrefix(q, 'request_id', filters.request_id, filters.request_id_prefix)
  setIdWithPrefix(q, 'trace_id', filters.trace_id, filters.trace_id_prefix)
  setStr(q, 'error_code', filters.error_code)
  setStr(q, 'error_message', filters.error_message)

  if (kind === 'runtime') {
    setStr(q, 'level', filters.level)
    setStr(q, 'method', filters.method)
    setStr(q, 'status_class', filters.status_class)
    setPositiveInt(q, 'status_code', filters.status_code)
    setStr(q, 'path', filters.path)
    setStr(q, 'ip', filters.ip)
    setPositiveInt(q, 'min_latency_ms', filters.min_latency_ms)
    setStr(q, 'user_id', filters.user_id)
    setStr(q, 'service', filters.service)
    setStr(q, 'module', filters.module)
  } else if (kind === 'action') {
    setStr(q, 'level', filters.level)
    setStr(q, 'method', filters.method)
    setBoolStr(q, 'success', filters.success)
    setStr(q, 'action_name', filters.action_name)
    setStr(q, 'action_name_like', filters.action_name_like)
    setStr(q, 'target_type', filters.target_type)
    setStr(q, 'target_id', filters.target_id)
    setStr(q, 'path', filters.path)
    setStr(q, 'user_id', filters.user_id)
    setStr(q, 'ip', filters.ip)
    setStr(q, 'module', filters.module)
  } else if (kind === 'login') {
    setStr(q, 'level', filters.level)
    setStr(q, 'login_type', filters.login_type)
    setBoolStr(q, 'success', filters.success)
    setStr(q, 'username', filters.username)
    setStr(q, 'ip', filters.ip)
    setStr(q, 'addr', filters.addr)
    setStr(q, 'user_id', filters.user_id)
    setStr(q, 'module', filters.module)
  } else if (kind === 'cdc' || kind === 'replay') {
    setStr(q, 'level', filters.level)
    setStr(q, 'stream', filters.stream)
    setStr(q, 'result', filters.result)
    setStr(q, 'source_table', filters.source_table)
    setStr(q, 'action', filters.action)
    setStr(q, 'target_key', filters.target_key)
    setIdWithPrefix(q, 'cdc_job_id', filters.cdc_job_id, filters.cdc_job_id_prefix)
    setStr(q, 'service', filters.service)
    setStr(q, 'module', filters.module)
  } else {
    setStr(q, 'scene', filters.scene)
    setStr(q, 'vendor', filters.vendor)
    setStr(q, 'model_like', filters.model_like)
    setBoolStr(q, 'success', filters.success)
    setBoolStr(q, 'stream', filters.ai_stream)
    setPositiveInt(q, 'min_latency_ms', filters.min_latency_ms)
    setStr(q, 'user_id', filters.user_id)
  }
  return q
}

const STRING_FILTER_KEYS: (keyof LogFilterState)[] = [
  'key',
  'start_at',
  'end_at',
  'level',
  'method',
  'status_class',
  'path',
  'ip',
  'addr',
  'user_id',
  'username',
  'login_type',
  'action_name',
  'action_name_like',
  'target_type',
  'target_id',
  'stream',
  'ai_stream',
  'source_table',
  'action',
  'target_key',
  'result',
  'cdc_job_id',
  'scene',
  'vendor',
  'model_like',
  'success',
  'request_id',
  'trace_id',
  'error_code',
  'error_message',
  'service',
  'module',
]

function parsePositiveInt(raw: unknown): number | null {
  const num = Number(raw)
  if (!Number.isFinite(num) || num <= 0) return null
  return Math.trunc(num)
}

function parseBoolFlag(raw: unknown): boolean {
  const val = String(raw ?? '').trim().toLowerCase()
  return val === '1' || val === 'true'
}

export function parseLogsRouteQuery(raw: Record<string, unknown>): {
  kind: LogKind
  page: number
  limit: number
  filters: LogFilterState
} {
  const kind = normalizeLogKind(raw.kind)
  const page = parsePositiveInt(raw.page) ?? 1
  const rawLimit = parsePositiveInt(raw.limit)
  const limit = rawLimit && (PAGE_SIZE_OPTIONS as readonly number[]).includes(rawLimit) ? rawLimit : 20
  const filters = createEmptyLogFilters()
  for (const key of STRING_FILTER_KEYS) {
    const val = raw[key]
    if (typeof val === 'string' && val.trim()) {
      ;(filters as unknown as Record<string, unknown>)[key] = val.trim()
    }
  }
  filters.status_code = parsePositiveInt(raw.status_code)
  filters.min_latency_ms = parsePositiveInt(raw.min_latency_ms)
  filters.request_id_prefix = parseBoolFlag(raw.request_id_prefix)
  filters.trace_id_prefix = parseBoolFlag(raw.trace_id_prefix)
  filters.cdc_job_id_prefix = parseBoolFlag(raw.cdc_job_id_prefix)
  return { kind, page, limit, filters }
}

export function buildLogsRouteQuery(
  kind: LogKind,
  page: number,
  limit: number,
  filters: LogFilterState,
): Record<string, string> {
  const out: Record<string, string> = { kind }
  if (page > 1) out.page = String(page)
  if (limit !== 20) out.limit = String(limit)
  for (const key of STRING_FILTER_KEYS) {
    const val = String(filters[key] ?? '').trim()
    if (val) out[key] = val
  }
  if (filters.status_code && filters.status_code > 0) out.status_code = String(Math.trunc(filters.status_code))
  if (filters.min_latency_ms && filters.min_latency_ms > 0) out.min_latency_ms = String(Math.trunc(filters.min_latency_ms))
  if (filters.request_id.trim() && filters.request_id_prefix) out.request_id_prefix = '1'
  if (filters.trace_id.trim() && filters.trace_id_prefix) out.trace_id_prefix = '1'
  if (filters.cdc_job_id.trim() && filters.cdc_job_id_prefix) out.cdc_job_id_prefix = '1'
  return out
}

export function createEmptyDeadLetterFilters(): DeadLetterFilterState {
  return {
    key: '',
    stream: '',
    status: '',
    source_table: '',
    action: '',
    error_code: '',
    cdc_job_id: '',
    start_at: '',
    end_at: '',
  }
}

const DEAD_LETTER_FILTER_KEYS: (keyof DeadLetterFilterState)[] = [
  'key',
  'stream',
  'status',
  'source_table',
  'action',
  'error_code',
  'cdc_job_id',
  'start_at',
  'end_at',
]

export function buildDeadLetterApiQuery(
  filters: DeadLetterFilterState,
  page: number,
  limit: number,
): Record<string, unknown> {
  const q: Record<string, unknown> = { page, limit }
  for (const key of DEAD_LETTER_FILTER_KEYS) {
    setStr(q, key, filters[key])
  }
  return q
}

export function parseDeadLetterRouteQuery(raw: Record<string, unknown>): {
  page: number
  limit: number
  filters: DeadLetterFilterState
} {
  const page = parsePositiveInt(raw.page) ?? 1
  const rawLimit = parsePositiveInt(raw.limit)
  const limit = rawLimit && (PAGE_SIZE_OPTIONS as readonly number[]).includes(rawLimit) ? rawLimit : 20
  const filters = createEmptyDeadLetterFilters()
  for (const key of DEAD_LETTER_FILTER_KEYS) {
    const val = raw[key]
    if (typeof val === 'string' && val.trim()) {
      filters[key] = val.trim()
    }
  }
  return { page, limit, filters }
}

export function buildDeadLetterRouteQuery(
  page: number,
  limit: number,
  filters: DeadLetterFilterState,
): Record<string, string> {
  const out: Record<string, string> = {}
  if (page > 1) out.page = String(page)
  if (limit !== 20) out.limit = String(limit)
  for (const key of DEAD_LETTER_FILTER_KEYS) {
    const val = filters[key].trim()
    if (val) out[key] = val
  }
  return out
}

function txt(row: Record<string, unknown>, key: string): string {
  return String(row[key] ?? '').trim()
}

function joinParts(parts: string[]): string {
  return parts.filter(Boolean).join(' · ')
}

export function buildChainTimeline(chain: ChainResponseLike): ChainTimelineItem[] {
  const items: ChainTimelineItem[] = []

  for (const row of chain.runtime_logs ?? []) {
    const status = Number(row.status_code) || 0
    const req = `${txt(row, 'method')} ${txt(row, 'path')}`.trim()
    items.push({
      id: `runtime-${txt(row, 'event_id')}`,
      source: 'runtime',
      sourceLabel: '运行日志',
      ts: txt(row, 'ts'),
      level: txt(row, 'level'),
      summary: req || txt(row, 'message') || '运行日志',
      detail: joinParts([txt(row, 'message'), txt(row, 'error_message'), row.latency_ms ? `${row.latency_ms}ms` : '']),
      statusTag: status ? String(status) : txt(row, 'level') || '-',
      statusType: status ? statusCodeTagType(status) : levelTagType(txt(row, 'level')),
    })
  }

  for (const row of chain.action_logs ?? []) {
    const ok = Number(row.success) === 1
    items.push({
      id: `action-${txt(row, 'event_id')}`,
      source: 'action',
      sourceLabel: '审计日志',
      ts: txt(row, 'ts'),
      level: txt(row, 'level'),
      summary: `${txt(row, 'action_name') || '操作'} (${txt(row, 'target_type') || '-'}#${txt(row, 'target_id') || '-'})`,
      detail: joinParts([txt(row, 'message'), txt(row, 'error_message')]),
      statusTag: ok ? '成功' : '失败',
      statusType: ok ? 'success' : 'error',
    })
  }

  for (const row of chain.login_logs ?? []) {
    const ok = Number(row.success) === 1
    items.push({
      id: `login-${txt(row, 'event_id')}`,
      source: 'login',
      sourceLabel: '登录日志',
      ts: txt(row, 'ts'),
      level: txt(row, 'level'),
      summary: `${txt(row, 'username') || '-'} · ${loginTypeLabel(txt(row, 'login_type'))}`,
      detail: joinParts([txt(row, 'reason'), txt(row, 'message')]),
      statusTag: ok ? '成功' : '失败',
      statusType: ok ? 'success' : 'error',
    })
  }

  for (const row of chain.cdc_logs ?? []) {
    const result = txt(row, 'result')
    items.push({
      id: `cdc-${txt(row, 'event_id')}`,
      source: 'cdc',
      sourceLabel: 'CDC 事件',
      ts: txt(row, 'ts'),
      level: txt(row, 'level'),
      summary: `${streamLabel(txt(row, 'stream'))} · ${txt(row, 'source_table') || '-'} (${cdcActionLabel(txt(row, 'action'))})`,
      detail: joinParts([txt(row, 'message'), txt(row, 'error_message')]),
      statusTag: cdcResultLabel(result),
      statusType: cdcResultTagType(result),
    })
  }

  for (const row of chain.replay_logs ?? []) {
    const result = txt(row, 'result')
    items.push({
      id: `replay-${txt(row, 'event_id')}`,
      source: 'replay',
      sourceLabel: '回放日志',
      ts: txt(row, 'ts'),
      level: txt(row, 'level'),
      summary: `${streamLabel(txt(row, 'stream'))} · ${txt(row, 'source_table') || '-'}`,
      detail: joinParts([txt(row, 'message'), txt(row, 'error_message')]),
      statusTag: replayResultLabel(result),
      statusType: cdcResultTagType(result),
    })
  }

  for (const row of chain.dlq ?? []) {
    const status = txt(row, 'status')
    items.push({
      id: `dlq-${txt(row, 'id')}`,
      source: 'dlq',
      sourceLabel: '同步死信',
      ts: txt(row, 'created_at') || txt(row, 'updated_at'),
      level: status === 'resolved' ? 'info' : 'error',
      summary: `${streamLabel(txt(row, 'stream'))} · ${txt(row, 'source_table') || '-'} (${cdcActionLabel(txt(row, 'action'))})`,
      detail: joinParts([txt(row, 'error_code'), txt(row, 'error_msg')]),
      statusTag: deadLetterStatusLabel(status),
      statusType: status === 'resolved' ? 'success' : 'warning',
    })
  }

  return items.sort((a, b) => a.ts.localeCompare(b.ts))
}
