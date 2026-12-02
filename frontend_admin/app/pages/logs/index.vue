<script setup lang="ts">
import { computed, h, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NAlert,
  NButton,
  NCard,
  NCheckbox,
  NDataTable,
  NDatePicker,
  NDrawer,
  NDrawerContent,
  NEmpty,
  NInput,
  NInputNumber,
  NPagination,
  NSelect,
  NSpin,
  NTab,
  NTabs,
  NTag,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns, SelectProps } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { getLogChain, getLogDetail, getLogs } from '~/services/admin'
import { SCENE_LABELS, aiResultLabel, sceneLabel } from '~/utils/aiTokens'
import { replayResultLabel, streamLabel } from '~/utils/deadLetters'
import { formatDateTime } from '~/utils/format'
import {
  CDC_ACTION_OPTIONS,
  CDC_RESULT_OPTIONS,
  CDC_STREAM_OPTIONS,
  HTTP_METHOD_OPTIONS,
  LEVEL_OPTIONS,
  LOG_KIND_OPTIONS,
  LOGIN_TYPE_OPTIONS,
  PAGE_SIZE_OPTIONS,
  REPLAY_RESULT_OPTIONS,
  STATUS_CLASS_OPTIONS,
  STREAM_BOOL_OPTIONS,
  SUCCESS_OPTIONS,
  TIME_PRESET_OPTIONS,
  buildChainTimeline,
  buildLogApiQuery,
  buildLogsRouteQuery,
  buildTimePresetRange,
  cdcActionLabel,
  cdcResultLabel,
  cdcResultTagType,
  countActiveAdvancedFilters,
  createEmptyLogFilters,
  formatPrettyJson,
  hasFuzzyWindowWarning,
  levelTagType,
  loginTypeLabel,
  parseLogsRouteQuery,
  statusCodeTagType,
} from '~/utils/logs'
import type { ChainTimelineItem, LogFilterState, LogKind, TimePreset } from '~/utils/logs'

type LogRow = Record<string, unknown>

const route = useRoute()
const router = useRouter()
const message = useMessage()

const initial = parseLogsRouteQuery(route.query as Record<string, unknown>)
const kind = ref<LogKind>(initial.kind)
const page = ref(initial.page)
const limit = ref(initial.limit)
const filters = reactive<LogFilterState>(initial.filters)
const showAdvanced = ref(countActiveAdvancedFilters(initial.kind, initial.filters) > 0)

const loading = ref(true)
const total = ref(0)
const rows = ref<LogRow[]>([])

const detailOpen = ref(false)
const detailLoading = ref(false)
const detailRecord = ref<LogRow | null>(null)
const chainLoading = ref(false)
const chainLoaded = ref(false)
const chainItems = ref<ChainTimelineItem[]>([])

const sceneOptions = Object.entries(SCENE_LABELS).map(([value, label]) => ({ label, value }))
// 11 个 AI 场景全部展开可见，避免默认虚拟滚动与 258px 高度截断末尾的「页面操控」(agent_dom)。
const sceneSelectThemeOverrides: NonNullable<SelectProps['themeOverrides']> = {
  peers: {
    InternalSelectMenu: {
      height: '420px',
    },
  },
}
const pageSizeOptions = [...PAGE_SIZE_OPTIONS]

const currentKindHint = computed(() => LOG_KIND_OPTIONS.find((item) => item.value === kind.value)?.hint ?? '')
const advancedCount = computed(() => countActiveAdvancedFilters(kind.value, filters))
const fuzzyWarning = computed(() => hasFuzzyWindowWarning(kind.value, filters))

const dateRangeValue = computed<[string, string] | null>({
  get() {
    if (filters.start_at && filters.end_at) {
      return [filters.start_at, filters.end_at]
    }
    return null
  },
  set(val) {
    if (Array.isArray(val) && val[0] && val[1]) {
      filters.start_at = val[0]
      filters.end_at = val[1]
    } else {
      filters.start_at = ''
      filters.end_at = ''
    }
  },
})

const keyPlaceholder = computed(() => {
  switch (kind.value) {
    case 'runtime':
      return '关键词：消息 / 路径 / 链路 ID / 错误信息'
    case 'action':
      return '关键词：操作名 / 目标对象 / 路径 / 链路 ID'
    case 'login':
      return '关键词：账号 / IP / 归属地 / 原因 / UA'
    case 'cdc':
    case 'replay':
      return '关键词：任务 ID / 源表 / 目标键 / 错误码'
    case 'ai':
      return '关键词：场景 / 供应商 / 模型 / 错误信息'
    default:
      return '输入关键词检索…'
  }
})

const text = (row: LogRow, field: string) => String(row[field] ?? '').trim()

function renderEllipsisCell(content: string, sub?: string) {
  return h('div', { class: 'log-cell-stack', title: sub ? `${content} — ${sub}` : content }, [
    h('div', { class: 'log-cell-primary' }, content || '-'),
    sub ? h('div', { class: 'log-cell-sub' }, sub) : null,
  ])
}

const tsColumn: DataTableColumns<LogRow>[number] = {
  title: '时间',
  key: 'ts',
  width: 156,
  render: (row) => h('span', { class: 'tabular-nums log-ts' }, formatDateTime(text(row, 'ts'))),
}

const actionColumn: DataTableColumns<LogRow>[number] = {
  title: '操作',
  key: '__actions',
  width: 72,
  align: 'right',
  render: (row) =>
    h(
      NButton,
      {
        size: 'small',
        tertiary: true,
        'data-role': 'log-detail-btn',
        onClick: () => openDetail(row),
      },
      { default: () => '详情' },
    ),
}

const columns = computed<DataTableColumns<LogRow>>(() => {
  switch (kind.value) {
    case 'runtime':
      return [
        tsColumn,
        {
          title: '级别',
          key: 'level',
          width: 78,
          render: (row) =>
            h(NTag, { size: 'small', type: levelTagType(text(row, 'level')) }, { default: () => text(row, 'level') || '-' }),
        },
        {
          title: '请求',
          key: 'path',
          minWidth: 210,
          render: (row) => renderEllipsisCell(`${text(row, 'method')} ${text(row, 'path')}`.trim() || '-', text(row, 'ip')),
        },
        {
          title: '状态 · 耗时',
          key: 'status_code',
          width: 128,
          render: (row) => {
            const code = Number(row.status_code) || 0
            const latency = Number(row.latency_ms) || 0
            return h('div', { class: 'log-inline-meta tabular-nums' }, [
              code > 0
                ? h(NTag, { size: 'small', type: statusCodeTagType(code) }, { default: () => String(code) })
                : h('span', { class: 'log-cell-sub' }, '-'),
              h('span', { class: 'log-cell-sub' }, `${latency}ms`),
            ])
          },
        },
        {
          title: '内容',
          key: 'message',
          minWidth: 200,
          render: (row) => renderEllipsisCell(text(row, 'message') || '-', text(row, 'error_message')),
        },
        actionColumn,
      ]

    case 'action':
      return [
        tsColumn,
        {
          title: '请求',
          key: 'path',
          minWidth: 190,
          render: (row) => renderEllipsisCell(`${text(row, 'method')} ${text(row, 'path')}`.trim() || '-', text(row, 'ip')),
        },
        {
          title: '动作 · 对象',
          key: 'action_name',
          minWidth: 180,
          render: (row) =>
            renderEllipsisCell(
              text(row, 'action_name') || '-',
              `${text(row, 'target_type') || '-'}#${text(row, 'target_id') || '-'}`,
            ),
        },
        {
          title: '结果 · 用户',
          key: 'success',
          width: 160,
          render: (row) => {
            const ok = Number(row.success) === 1
            const status = Number(row.status_code) || 0
            return h('div', { class: 'log-cell-stack' }, [
              h('div', { class: 'log-inline-meta' }, [
                h(NTag, { size: 'small', type: ok ? 'success' : 'error' }, { default: () => (ok ? '成功' : '失败') }),
                status > 0 ? h('span', { class: 'log-cell-sub tabular-nums' }, String(status)) : null,
              ]),
              text(row, 'user_id') ? h('div', { class: 'log-cell-sub admin-mono' }, `UID ${text(row, 'user_id')}`) : null,
            ])
          },
        },
        {
          title: '内容',
          key: 'message',
          minWidth: 170,
          render: (row) => renderEllipsisCell(text(row, 'message') || '-', text(row, 'error_message')),
        },
        actionColumn,
      ]

    case 'login':
      return [
        tsColumn,
        {
          title: '账号 · 方式',
          key: 'username',
          width: 170,
          render: (row) => renderEllipsisCell(text(row, 'username') || '-', loginTypeLabel(text(row, 'login_type'))),
        },
        {
          title: '结果',
          key: 'success',
          width: 78,
          render: (row) => {
            const ok = Number(row.success) === 1
            return h(NTag, { size: 'small', type: ok ? 'success' : 'error' }, { default: () => (ok ? '成功' : '失败') })
          },
        },
        {
          title: '来源 IP · 归属地',
          key: 'ip',
          minWidth: 180,
          render: (row) => renderEllipsisCell(text(row, 'ip') || '-', text(row, 'addr')),
        },
        {
          title: '说明',
          key: 'reason',
          minWidth: 200,
          render: (row) => renderEllipsisCell(text(row, 'reason') || text(row, 'message') || '-', text(row, 'error_message')),
        },
        actionColumn,
      ]

    case 'cdc':
      return [
        tsColumn,
        {
          title: '来源流',
          key: 'stream',
          width: 148,
          render: (row) => streamLabel(text(row, 'stream')),
        },
        {
          title: '源表 · 动作',
          key: 'source_table',
          minWidth: 170,
          render: (row) => renderEllipsisCell(text(row, 'source_table') || '-', cdcActionLabel(text(row, 'action'))),
        },
        {
          title: '结果 · 重试',
          key: 'result',
          width: 120,
          render: (row) => {
            const res = text(row, 'result')
            return h('div', { class: 'log-inline-meta' }, [
              h(NTag, { size: 'small', type: cdcResultTagType(res) }, { default: () => cdcResultLabel(res) }),
              h('span', { class: 'log-cell-sub tabular-nums' }, `#${Number(row.retry_count) || 0}`),
            ])
          },
        },
        {
          title: '目标 · 说明',
          key: 'message',
          minWidth: 190,
          render: (row) =>
            renderEllipsisCell(text(row, 'target_key') || text(row, 'cdc_job_id') || '-', text(row, 'error_message') || text(row, 'message')),
        },
        actionColumn,
      ]

    case 'replay':
      return [
        tsColumn,
        {
          title: '来源流',
          key: 'stream',
          width: 148,
          render: (row) => streamLabel(text(row, 'stream')),
        },
        {
          title: '源表 · 动作',
          key: 'source_table',
          minWidth: 160,
          render: (row) => renderEllipsisCell(text(row, 'source_table') || '-', cdcActionLabel(text(row, 'action'))),
        },
        {
          title: '重投结果',
          key: 'result',
          width: 108,
          render: (row) => {
            const res = text(row, 'result')
            return h(NTag, { size: 'small', type: cdcResultTagType(res) }, { default: () => replayResultLabel(res) })
          },
        },
        {
          title: 'CDC 任务 · 说明',
          key: 'cdc_job_id',
          minWidth: 220,
          render: (row) => renderEllipsisCell(text(row, 'cdc_job_id') || '-', text(row, 'error_message') || text(row, 'message')),
        },
        actionColumn,
      ]

    default:
      return [
        tsColumn,
        {
          title: '场景',
          key: 'scene',
          width: 112,
          render: (row) => h(NTag, { size: 'small', bordered: false }, { default: () => sceneLabel(text(row, 'scene')) }),
        },
        {
          title: '模型',
          key: 'model',
          minWidth: 185,
          render: (row) => renderEllipsisCell(text(row, 'model') || '-', text(row, 'vendor')),
        },
        {
          title: 'Token · 耗时',
          key: 'total_tokens',
          minWidth: 185,
          render: (row) => {
            const latency = Number(row.latency_ms) || 0
            if (Number(row.usage_available) !== 1) {
              return renderEllipsisCell('-', `${latency}ms${Number(row.stream) === 1 ? ' · 流式' : ''}`)
            }
            const prompt = text(row, 'prompt_tokens') || '0'
            const cached = text(row, 'cached_tokens') || '0'
            const completion = text(row, 'completion_tokens') || '0'
            const sum = text(row, 'total_tokens') || '0'
            return renderEllipsisCell(`${prompt} / ${cached} / ${completion} / ${sum}`, `${latency}ms${Number(row.stream) === 1 ? ' · 流式' : ''}`)
          },
        },
        {
          title: '结果',
          key: 'success',
          width: 80,
          render: (row) =>
            h(
              NTag,
              { size: 'small', type: Number(row.success) === 1 ? 'success' : 'error' },
              { default: () => aiResultLabel(Number(row.success)) },
            ),
        },
        actionColumn,
      ]
  }
})

let refreshSeq = 0
let syncingUrl = false

function syncUrl() {
  const nextQuery = buildLogsRouteQuery(kind.value, page.value, limit.value, filters)
  const currentQuery = route.query as Record<string, string>
  const sameKeys = Object.keys(nextQuery).length === Object.keys(currentQuery).length
  const identical = sameKeys && Object.entries(nextQuery).every(([k, v]) => String(currentQuery[k] ?? '') === v)
  if (identical) return
  syncingUrl = true
  void Promise.resolve(router.replace({ query: nextQuery })).finally(() => {
    syncingUrl = false
  })
}

async function fetchLogsList() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const query = buildLogApiQuery(kind.value, filters, page.value, limit.value)
    const data = await getLogs(kind.value as 'runtime', query)
    if (seq !== refreshSeq) return
    rows.value = (data.list as unknown as LogRow[]) || []
    total.value = data.count || 0
  } catch (err) {
    if (seq === refreshSeq) {
      message.error(err instanceof Error && err.message ? err.message : '日志加载失败')
    }
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function applySearch() {
  if (fuzzyWarning.value) {
    message.warning(fuzzyWarning.value)
    return
  }
  page.value = 1
  syncUrl()
  void fetchLogsList()
}

function resetFilters() {
  Object.assign(filters, createEmptyLogFilters())
  page.value = 1
  syncUrl()
  void fetchLogsList()
}

function applyPreset(preset: TimePreset) {
  const [start, end] = buildTimePresetRange(preset)
  filters.start_at = start
  filters.end_at = end
  applySearch()
}

function switchKind(value: string) {
  const nextKind = value as LogKind
  if (nextKind === kind.value) return
  kind.value = nextKind
  Object.assign(filters, createEmptyLogFilters())
  showAdvanced.value = false
  page.value = 1
  syncUrl()
  void fetchLogsList()
}

function onPageChange(nextPage: number) {
  page.value = nextPage
  syncUrl()
  void fetchLogsList()
}

function onPageSizeChange(nextLimit: number) {
  limit.value = nextLimit
  page.value = 1
  syncUrl()
  void fetchLogsList()
}

const detailTraceIds = computed(() => {
  const rec = detailRecord.value
  if (!rec) return { request_id: '', trace_id: '', cdc_job_id: '' }
  return {
    request_id: text(rec, 'request_id'),
    trace_id: text(rec, 'trace_id'),
    cdc_job_id: text(rec, 'cdc_job_id'),
  }
})

const canTraceChain = computed(
  () => Boolean(detailTraceIds.value.request_id || detailTraceIds.value.trace_id || detailTraceIds.value.cdc_job_id),
)

const detailMetaEntries = computed(() => {
  const rec = detailRecord.value
  if (!rec) return [] as { label: string; value: string }[]
  const skip = new Set(['error_stack', 'request_body', 'response_body', 'extra_json', 'request_id', 'trace_id', 'cdc_job_id'])
  const labelMap: Record<string, string> = {
    event_id: '事件 ID',
    ts: '时间',
    service: '服务',
    env: '环境',
    host: '主机',
    instance_id: '实例',
    level: '级别',
    message: '消息',
    file: '文件',
    func: '函数',
    user_id: '用户 ID',
    ip: 'IP',
    addr: '归属地',
    ua: 'User-Agent',
    method: '方法',
    path: '路径',
    status_code: '状态码',
    latency_ms: '耗时(ms)',
    event_name: '事件名',
    action_name: '操作名',
    target_type: '目标类型',
    target_id: '目标 ID',
    username: '账号',
    login_type: '登录方式',
    success: '是否成功',
    reason: '原因',
    stream: '来源流',
    source_table: '源表',
    action: '动作',
    target_key: '目标键',
    retry_count: '重试次数',
    result: '结果',
    scene: '场景',
    vendor: '供应商',
    model: '模型',
    attempts: '尝试次数',
    prompt_tokens: 'Prompt Token',
    cached_tokens: '缓存命中 Token',
    completion_tokens: 'Completion Token',
    reasoning_tokens: '思考 Token',
    total_tokens: '合计 Token',
    error_code: '错误码',
    error_message: '错误信息',
    error_type: '错误类型',
  }
  return Object.entries(rec)
    .filter(([k, v]) => !skip.has(k) && v !== '' && v !== null && v !== undefined)
    .map(([k, v]) => ({
      label: labelMap[k] ?? k,
      value: k === 'ts' ? formatDateTime(String(v)) : String(v),
    }))
})

async function openDetail(row: LogRow) {
  detailRecord.value = { ...row }
  detailOpen.value = true
  chainLoaded.value = false
  chainItems.value = []

  const id = text(row, 'event_id')
  if (!id) return
  detailLoading.value = true
  try {
    const full = await getLogDetail(kind.value, id)
    if (detailOpen.value && text(detailRecord.value ?? {}, 'event_id') === id) {
      detailRecord.value = full as LogRow
    }
  } catch {
    // 列表行已兜底展示，拉详情失败仅轻提示。
    message.warning('完整详情加载失败，当前展示列表摘要')
  } finally {
    detailLoading.value = false
  }
}

async function copyText(value: string, label: string) {
  if (!value) return
  try {
    await navigator.clipboard.writeText(value)
    message.success(`已复制 ${label}`)
  } catch {
    message.error('复制失败，请手动选中复制')
  }
}

async function loadChain() {
  const { request_id, trace_id, cdc_job_id } = detailTraceIds.value
  if (!request_id && !trace_id && !cdc_job_id) return
  chainLoading.value = true
  try {
    const res = await getLogChain({
      request_id: request_id || undefined,
      trace_id: trace_id || undefined,
      cdc_job_id: cdc_job_id || undefined,
      limit: 100,
    })
    chainItems.value = buildChainTimeline(res)
    chainLoaded.value = true
  } catch (err) {
    message.error(err instanceof Error && err.message ? err.message : '全链路查询失败')
  } finally {
    chainLoading.value = false
  }
}

watch(
  () => route.query,
  (raw) => {
    if (syncingUrl) return
    const parsed = parseLogsRouteQuery(raw as Record<string, unknown>)
    kind.value = parsed.kind
    page.value = parsed.page
    limit.value = parsed.limit
    Object.assign(filters, parsed.filters)
    if (countActiveAdvancedFilters(parsed.kind, parsed.filters) > 0) {
      showAdvanced.value = true
    }
    void fetchLogsList()
  },
)

onMounted(() => {
  void fetchLogsList()
})
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="log-card-title">
        <span>运行日志</span>
        <AdminInfoTip :text="currentKindHint" label="当前日志类型说明" />
      </div>
    </template>
    <template #header-extra>
      <span class="admin-hint tabular-nums">共 {{ total }} 条</span>
    </template>

    <NTabs :value="kind" type="line" @update:value="switchKind">
      <NTab v-for="item in LOG_KIND_OPTIONS" :key="item.value" :name="item.value">
        {{ item.label }}
      </NTab>
    </NTabs>

    <div class="log-search-bar">
      <div class="log-search-primary">
        <NInput
          v-model:value="filters.key"
          clearable
          data-role="log-key-input"
          class="log-search-key"
          aria-label="关键词检索"
          :placeholder="keyPlaceholder"
          @keydown.enter="applySearch"
        />

        <NDatePicker
          v-model:formatted-value="dateRangeValue"
          type="datetimerange"
          value-format="yyyy-MM-dd HH:mm:ss"
          clearable
          class="log-search-date"
          start-placeholder="开始时间（默认近 7 天）"
          end-placeholder="结束时间"
          @update:formatted-value="applySearch"
        />

        <div class="log-presets">
          <NButton
            v-for="preset in TIME_PRESET_OPTIONS"
            :key="preset.value"
            size="small"
            quaternary
            @click="applyPreset(preset.value)"
          >
            {{ preset.label }}
          </NButton>
        </div>

        <template v-if="kind === 'runtime'">
          <NSelect
            v-model:value="filters.level"
            :options="LEVEL_OPTIONS"
            clearable
            placeholder="级别"
            class="log-select-sm"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.method"
            :options="HTTP_METHOD_OPTIONS"
            clearable
            placeholder="方法"
            class="log-select-sm"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.status_class"
            :options="STATUS_CLASS_OPTIONS"
            clearable
            placeholder="状态段"
            class="log-select-md"
            @update:value="applySearch"
          />
        </template>

        <template v-else-if="kind === 'action'">
          <NSelect
            v-model:value="filters.method"
            :options="HTTP_METHOD_OPTIONS"
            clearable
            placeholder="方法"
            class="log-select-sm"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.success"
            :options="SUCCESS_OPTIONS"
            clearable
            placeholder="结果"
            class="log-select-sm"
            @update:value="applySearch"
          />
        </template>

        <template v-else-if="kind === 'login'">
          <NSelect
            v-model:value="filters.login_type"
            :options="LOGIN_TYPE_OPTIONS"
            clearable
            placeholder="登录方式"
            class="log-select-md"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.success"
            :options="SUCCESS_OPTIONS"
            clearable
            placeholder="结果"
            class="log-select-sm"
            @update:value="applySearch"
          />
        </template>

        <template v-else-if="kind === 'cdc'">
          <NSelect
            v-model:value="filters.stream"
            :options="CDC_STREAM_OPTIONS"
            clearable
            placeholder="来源流"
            class="log-select-lg"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.result"
            :options="CDC_RESULT_OPTIONS"
            clearable
            placeholder="结果"
            class="log-select-sm"
            @update:value="applySearch"
          />
        </template>

        <template v-else-if="kind === 'replay'">
          <NSelect
            v-model:value="filters.stream"
            :options="CDC_STREAM_OPTIONS"
            clearable
            placeholder="来源流"
            class="log-select-lg"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.result"
            :options="REPLAY_RESULT_OPTIONS"
            clearable
            placeholder="重投结果"
            class="log-select-md"
            @update:value="applySearch"
          />
        </template>

        <template v-else>
          <NSelect
            v-model:value="filters.scene"
            :options="sceneOptions"
            :virtual-scroll="false"
            :theme-overrides="sceneSelectThemeOverrides"
            clearable
            data-role="log-ai-scene-select"
            placeholder="场景"
            class="log-select-md"
            @update:value="applySearch"
          />
          <NSelect
            v-model:value="filters.success"
            :options="SUCCESS_OPTIONS"
            clearable
            placeholder="结果"
            class="log-select-sm"
            @update:value="applySearch"
          />
        </template>

        <div class="log-search-actions">
          <NButton type="primary" :loading="loading" data-role="log-search-submit" @click="applySearch">
            查询
          </NButton>
          <NButton secondary data-role="log-search-reset" @click="resetFilters">重置</NButton>
          <NButton quaternary data-role="log-advanced-toggle" @click="showAdvanced = !showAdvanced">
            {{ showAdvanced ? '收起筛选' : '高级筛选' }}{{ advancedCount > 0 ? ` (${advancedCount})` : '' }}
          </NButton>
        </div>
      </div>

      <NAlert v-if="fuzzyWarning" type="warning" :bordered="false" class="log-fuzzy-alert">
        {{ fuzzyWarning }}
      </NAlert>

      <div v-show="showAdvanced" class="log-search-advanced">
        <template v-if="kind === 'runtime'">
          <NInputNumber v-model:value="filters.status_code" :min="100" :max="599" clearable placeholder="精确状态码" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.path" clearable placeholder="请求路径（包含）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.ip" clearable placeholder="来源 IP" @keydown.enter="applySearch" />
          <NInputNumber v-model:value="filters.min_latency_ms" :min="1" clearable placeholder="最小耗时 (ms)" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.user_id" clearable placeholder="用户 ID" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.service" clearable placeholder="服务名" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.module" clearable placeholder="模块（包含）" @keydown.enter="applySearch" />
        </template>

        <template v-else-if="kind === 'action'">
          <NSelect v-model:value="filters.level" :options="LEVEL_OPTIONS" clearable placeholder="日志级别" />
          <NInput v-model:value="filters.action_name_like" clearable placeholder="动作名（模糊）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.target_type" clearable placeholder="目标类型" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.target_id" clearable placeholder="目标 ID（模糊）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.path" clearable placeholder="请求路径（包含）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.user_id" clearable placeholder="用户 ID" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.ip" clearable placeholder="来源 IP" @keydown.enter="applySearch" />
        </template>

        <template v-else-if="kind === 'login'">
          <NSelect v-model:value="filters.level" :options="LEVEL_OPTIONS" clearable placeholder="日志级别" />
          <NInput
            v-model:value="filters.event_name"
            clearable
            data-role="log-login-event-name"
            placeholder="事件名（模糊）"
            @keydown.enter="applySearch"
          />
          <NInput v-model:value="filters.username" clearable placeholder="账号（模糊）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.ip" clearable placeholder="来源 IP" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.addr" clearable placeholder="归属地（模糊）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.user_id" clearable placeholder="用户 ID" @keydown.enter="applySearch" />
        </template>

        <template v-else-if="kind === 'cdc' || kind === 'replay'">
          <NSelect v-model:value="filters.level" :options="LEVEL_OPTIONS" clearable placeholder="日志级别" />
          <NInput v-model:value="filters.source_table" clearable placeholder="源表（精确）" @keydown.enter="applySearch" />
          <NSelect v-model:value="filters.action" :options="CDC_ACTION_OPTIONS" clearable placeholder="动作类型" />
          <NInput v-model:value="filters.target_key" clearable placeholder="目标键（模糊）" @keydown.enter="applySearch" />
          <div class="log-prefix-field">
            <NInput v-model:value="filters.cdc_job_id" clearable placeholder="CDC 任务 ID" @keydown.enter="applySearch" />
            <NCheckbox v-model:checked="filters.cdc_job_id_prefix">前缀</NCheckbox>
          </div>
        </template>

        <template v-else>
          <NInput v-model:value="filters.vendor" clearable placeholder="供应商（精确）" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.model_like" clearable placeholder="模型名（模糊）" @keydown.enter="applySearch" />
          <NSelect v-model:value="filters.ai_stream" :options="STREAM_BOOL_OPTIONS" clearable placeholder="流式标记" />
          <NInputNumber v-model:value="filters.min_latency_ms" :min="1" clearable placeholder="最小耗时 (ms)" @keydown.enter="applySearch" />
          <NInput v-model:value="filters.user_id" clearable placeholder="用户 ID" @keydown.enter="applySearch" />
        </template>

        <div class="log-prefix-field">
          <NInput v-model:value="filters.request_id" clearable placeholder="Request ID" @keydown.enter="applySearch" />
          <NCheckbox v-model:checked="filters.request_id_prefix">前缀</NCheckbox>
        </div>
        <div class="log-prefix-field">
          <NInput v-model:value="filters.trace_id" clearable placeholder="Trace ID" @keydown.enter="applySearch" />
          <NCheckbox v-model:checked="filters.trace_id_prefix">前缀</NCheckbox>
        </div>
        <NInput v-model:value="filters.error_code" clearable placeholder="错误码" @keydown.enter="applySearch" />
        <NInput v-model:value="filters.error_message" clearable placeholder="错误信息（模糊）" @keydown.enter="applySearch" />
      </div>
    </div>

    <NDataTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :bordered="false"
      :row-key="(row: LogRow) => String(row.event_id || row.id || '')"
    />

    <div class="log-pagination">
      <NPagination
        :page="page"
        :page-size="limit"
        :item-count="total"
        :page-sizes="pageSizeOptions"
        show-size-picker
        @update:page="onPageChange"
        @update:page-size="onPageSizeChange"
      />
    </div>

    <NDrawer v-model:show="detailOpen" :width="640" placement="right">
      <NDrawerContent title="日志详情" closable>
        <NSpin :show="detailLoading">
          <template v-if="detailRecord">
            <div v-if="canTraceChain" class="log-trace-bar">
              <div class="log-trace-ids">
                <NButton
                  v-if="detailTraceIds.request_id"
                  size="tiny"
                  secondary
                  @click="copyText(detailTraceIds.request_id, 'request_id')"
                >
                  复制 Request ID: {{ detailTraceIds.request_id }}
                </NButton>
                <NButton
                  v-if="detailTraceIds.trace_id"
                  size="tiny"
                  secondary
                  @click="copyText(detailTraceIds.trace_id, 'trace_id')"
                >
                  复制 Trace ID: {{ detailTraceIds.trace_id }}
                </NButton>
                <NButton
                  v-if="detailTraceIds.cdc_job_id"
                  size="tiny"
                  secondary
                  @click="copyText(detailTraceIds.cdc_job_id, 'cdc_job_id')"
                >
                  复制 CDC Job: {{ detailTraceIds.cdc_job_id }}
                </NButton>
              </div>
              <NButton
                size="small"
                type="primary"
                secondary
                :loading="chainLoading"
                data-role="log-chain-btn"
                @click="loadChain"
              >
                查看全链路
              </NButton>
            </div>

            <div class="log-meta-grid">
              <div v-for="entry in detailMetaEntries" :key="entry.label" class="log-meta-item">
                <span class="log-meta-label">{{ entry.label }}</span>
                <span class="log-meta-value">{{ entry.value }}</span>
              </div>
            </div>

            <div v-if="text(detailRecord, 'error_stack')" class="log-detail-block">
              <div class="log-detail-block__title">错误堆栈</div>
              <pre class="log-pre log-pre--error">{{ text(detailRecord, 'error_stack') }}</pre>
            </div>

            <div v-if="text(detailRecord, 'request_body')" class="log-detail-block">
              <div class="log-detail-block__title">请求体</div>
              <pre class="log-pre">{{ formatPrettyJson(text(detailRecord, 'request_body')) }}</pre>
            </div>

            <div v-if="text(detailRecord, 'response_body')" class="log-detail-block">
              <div class="log-detail-block__title">响应体</div>
              <pre class="log-pre">{{ formatPrettyJson(text(detailRecord, 'response_body')) }}</pre>
            </div>

            <div v-if="text(detailRecord, 'extra_json')" class="log-detail-block">
              <div class="log-detail-block__title">扩展 JSON</div>
              <pre class="log-pre">{{ formatPrettyJson(text(detailRecord, 'extra_json')) }}</pre>
            </div>

            <div v-if="chainLoaded" class="log-detail-block" data-role="log-chain-timeline">
              <div class="log-detail-block__title">跨表全链路时间轴（{{ chainItems.length }} 条）</div>
              <NEmpty v-if="chainItems.length === 0" description="未检索到关联链路事件" />
              <ol v-else class="log-chain-list">
                <li v-for="item in chainItems" :key="item.id" class="log-chain-item">
                  <div class="log-chain-head">
                    <NTag size="small" bordered>{{ item.sourceLabel }}</NTag>
                    <NTag size="small" :type="item.statusType">{{ item.statusTag }}</NTag>
                    <span class="log-chain-ts tabular-nums">{{ formatDateTime(item.ts) }}</span>
                  </div>
                  <div class="log-chain-summary">{{ item.summary }}</div>
                  <div v-if="item.detail" class="log-chain-detail">{{ item.detail }}</div>
                </li>
              </ol>
            </div>
          </template>
        </NSpin>
      </NDrawerContent>
    </NDrawer>
  </NCard>
</template>

<style scoped>
.log-card-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.log-search-bar {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin: 12px 0 14px;
}

.log-search-primary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.log-search-key {
  flex: 1 1 220px;
  min-width: 200px;
}

.log-search-date {
  width: 320px;
  max-width: 100%;
}

.log-presets {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 2px;
}

.log-select-sm {
  width: 108px;
}

.log-select-md {
  width: 132px;
}

.log-select-lg {
  width: 168px;
}

.log-search-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
}

.log-fuzzy-alert {
  border-radius: var(--radius-sm);
}

.log-search-advanced {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 8px;
  padding: 12px;
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
}

.log-prefix-field {
  display: flex;
  align-items: center;
  gap: 6px;
}

.log-cell-stack {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.log-cell-primary {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-ink);
}

.log-cell-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--color-ink-muted);
}

.log-inline-meta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.log-ts {
  font-size: 12.5px;
  color: var(--color-ink-muted);
}

.log-pagination {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.log-trace-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  margin-bottom: 14px;
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
}

.log-trace-ids {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.log-meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 14px;
  margin-bottom: 14px;
}

.log-meta-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px 8px;
  background: var(--color-surface);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  min-width: 0;
}

.log-meta-label {
  font-size: 11.5px;
  color: var(--color-ink-muted);
}

.log-meta-value {
  font-size: 13px;
  color: var(--color-ink);
  word-break: break-all;
}

.log-detail-block {
  margin-top: 14px;
}

.log-detail-block__title {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-ink);
  margin-bottom: 6px;
}

.log-pre {
  margin: 0;
  padding: 10px 12px;
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-ink);
  overflow-x: auto;
  max-height: 280px;
  white-space: pre-wrap;
  word-break: break-word;
}

.log-pre--error {
  background: var(--color-danger-soft);
  border-color: var(--color-danger-line);
  color: var(--color-danger-ink);
}

.log-chain-list {
  list-style: none;
  margin: 0;
  padding: 0 0 0 12px;
  border-left: 2px solid var(--color-line);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.log-chain-item {
  padding: 8px 10px;
  background: var(--color-surface);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
}

.log-chain-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 4px;
}

.log-chain-ts {
  margin-left: auto;
  font-size: 12px;
  color: var(--color-ink-muted);
}

.log-chain-summary {
  font-size: 13px;
  font-weight: 500;
  color: var(--color-ink);
  word-break: break-word;
}

.log-chain-detail {
  margin-top: 2px;
  font-size: 12px;
  color: var(--color-ink-muted);
  word-break: break-word;
}
</style>
