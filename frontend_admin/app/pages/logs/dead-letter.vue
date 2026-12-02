<script setup lang="ts">
import { computed, h, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NButton,
  NCard,
  NDataTable,
  NDatePicker,
  NDrawer,
  NDrawerContent,
  NInput,
  NPagination,
  NSelect,
  NSpin,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { deleteDeadLetters, getDeadLetterDetail, getDeadLetters, replayDeadLetters } from '~/services/admin'
import type { DeadLetterDetail, DeadLetterItem } from '~/types/api'
import { canReplay, deadLetterStatusLabel, replayResultLabel, streamLabel } from '~/utils/deadLetters'
import { formatDateTime } from '~/utils/format'
import {
  CDC_ACTION_OPTIONS,
  CDC_STREAM_OPTIONS,
  PAGE_SIZE_OPTIONS,
  buildDeadLetterApiQuery,
  buildDeadLetterRouteQuery,
  cdcActionLabel,
  createEmptyDeadLetterFilters,
  formatPrettyJson,
  parseDeadLetterRouteQuery,
} from '~/utils/logs'
import type { DeadLetterFilterState } from '~/utils/logs'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const dialog = useDialog()

const initial = parseDeadLetterRouteQuery(route.query as Record<string, unknown>)
const page = ref(initial.page)
const limit = ref(initial.limit)
const filters = reactive<DeadLetterFilterState>(initial.filters)

const loading = ref(true)
const replaying = ref(false)
const deleting = ref(false)
const total = ref(0)
const rows = ref<DeadLetterItem[]>([])
const checked = ref<string[]>([])

const detailOpen = ref(false)
const detailLoading = ref(false)
const detailItem = ref<DeadLetterDetail | null>(null)

const pageSizeOptions = [...PAGE_SIZE_OPTIONS]

const statusOptions = [
  { label: deadLetterStatusLabel('pending'), value: 'pending' },
  { label: deadLetterStatusLabel('resolved'), value: 'resolved' },
]

const dlqTipText =
  '数据同步（MySQL → 搜索 / 领域事件）重试耗尽后的失败留证。勾选后可批量重投（自动跳过已解决记录）或物理清理；物理删除只删失败快照，不影响源数据与 outbox 消息。'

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

function renderStack(primary: string, secondary?: string, mono = false) {
  return h('div', { class: 'dlq-cell-stack', title: secondary ? `${primary} — ${secondary}` : primary }, [
    h('div', { class: mono ? 'dlq-cell-primary admin-mono' : 'dlq-cell-primary' }, primary || '-'),
    secondary ? h('div', { class: 'dlq-cell-sub' }, secondary) : null,
  ])
}

function jumpToReplay(cdcJobId: string) {
  void router.push({
    path: '/logs',
    query: cdcJobId ? { kind: 'replay', cdc_job_id: cdcJobId } : { kind: 'replay' },
  })
}

const columns: DataTableColumns<DeadLetterItem> = [
  { type: 'selection', width: 40 },
  {
    title: '状态',
    key: 'status',
    width: 76,
    render: (row) =>
      h(
        NTag,
        { size: 'small', type: row.status === 'resolved' ? 'success' : 'warning' },
        { default: () => deadLetterStatusLabel(row.status) },
      ),
  },
  {
    title: '来源 · 源表',
    key: 'stream',
    minWidth: 155,
    render: (row) => renderStack(streamLabel(row.stream), `${row.source_table || '-'} · ${cdcActionLabel(row.action)}`),
  },
  {
    title: '任务 · 目标键',
    key: 'cdc_job_id',
    minWidth: 175,
    render: (row) => renderStack(row.cdc_job_id || '-', row.target_key, true),
  },
  {
    title: '重试 · 最后错误',
    key: 'error_msg',
    minWidth: 170,
    render: (row) =>
      renderStack(
        `${row.error_code || ''} ${row.error_msg || ''}`.trim() || '-',
        `重试 ${row.retry_count} 次`,
      ),
  },
  {
    title: '时间',
    key: 'updated_at',
    width: 136,
    render: (row) => h('span', { class: 'dlq-ts tabular-nums' }, formatDateTime(row.updated_at || row.created_at)),
  },
  {
    title: '操作',
    key: 'actions',
    width: 148,
    align: 'right',
    render: (row) =>
      h('div', { class: 'dlq-row-actions' }, [
        h(
          NButton,
          {
            size: 'small',
            tertiary: true,
            'data-role': `dead-letter-detail-${row.id}`,
            onClick: () => openDetail(row),
          },
          { default: () => '详情' },
        ),
        h(
          NButton,
          {
            size: 'small',
            quaternary: true,
            'data-role': `dead-letter-replay-link-${row.id}`,
            onClick: () => jumpToReplay(row.cdc_job_id),
          },
          { default: () => '回放' },
        ),
        h(
          NButton,
          {
            size: 'small',
            tertiary: true,
            type: 'error',
            loading: deleting.value,
            'data-role': `dead-letter-delete-${row.id}`,
            onClick: () => askDelete([String(row.id)]),
          },
          { default: () => '删除' },
        ),
      ]),
  },
]

let refreshSeq = 0
let syncingUrl = false

function syncUrl() {
  const nextQuery = buildDeadLetterRouteQuery(page.value, limit.value, filters)
  const currentQuery = route.query as Record<string, string>
  const sameKeys = Object.keys(nextQuery).length === Object.keys(currentQuery).length
  const identical = sameKeys && Object.entries(nextQuery).every(([k, v]) => String(currentQuery[k] ?? '') === v)
  if (identical) return
  syncingUrl = true
  void Promise.resolve(router.replace({ query: nextQuery })).finally(() => {
    syncingUrl = false
  })
}

async function fetchDeadLetters() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const query = buildDeadLetterApiQuery(filters, page.value, limit.value)
    const data = await getDeadLetters(query)
    if (seq !== refreshSeq) return
    rows.value = data.list || []
    total.value = data.count || 0
    checked.value = []
  } catch (err) {
    if (seq === refreshSeq) {
      message.error(err instanceof Error && err.message ? err.message : '死信列表加载失败')
    }
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function applySearch() {
  page.value = 1
  syncUrl()
  void fetchDeadLetters()
}

function resetFilters() {
  Object.assign(filters, createEmptyDeadLetterFilters())
  page.value = 1
  syncUrl()
  void fetchDeadLetters()
}

function onPageChange(nextPage: number) {
  page.value = nextPage
  syncUrl()
  void fetchDeadLetters()
}

function onPageSizeChange(nextLimit: number) {
  limit.value = nextLimit
  page.value = 1
  syncUrl()
  void fetchDeadLetters()
}

async function openDetail(row: DeadLetterItem) {
  detailItem.value = { ...row, payload_json: '' }
  detailOpen.value = true
  detailLoading.value = true
  try {
    const full = await getDeadLetterDetail(String(row.id))
    if (detailOpen.value && String(detailItem.value?.id ?? '') === String(row.id)) {
      detailItem.value = full
    }
  } catch {
    message.warning('完整载荷加载失败，当前展示列表摘要')
  } finally {
    detailLoading.value = false
  }
}

async function copyJobId(jobId: string) {
  if (!jobId) return
  try {
    await navigator.clipboard.writeText(jobId)
    message.success('已复制 CDC 任务 ID')
  } catch {
    message.error('复制失败，请手动选中复制')
  }
}

function doReplay() {
  if (checked.value.length === 0) {
    message.warning('请先勾选要重投的记录')
    return
  }
  const selectedSet = new Set(checked.value)
  const selectedRows = rows.value.filter((row) => selectedSet.has(String(row.id)))
  const pendingIds = selectedRows.filter((row) => canReplay(row.status)).map((row) => String(row.id))
  const skippedCount = selectedRows.length - pendingIds.length

  if (pendingIds.length === 0) {
    message.warning('所选记录均已解决，无需重投；如需清理请点击「删除选中」')
    return
  }

  const skipNote = skippedCount > 0 ? `（已自动跳过 ${skippedCount} 条已解决记录）` : ''
  dialog.warning({
    title: '重投死信',
    content: `将重投 ${pendingIds.length} 条待处理记录${skipNote}；不支持自动重投的来源会提示手工修复方式。`,
    positiveText: '开始重投',
    negativeText: '取消',
    async onPositiveClick() {
      replaying.value = true
      try {
        const data = await replayDeadLetters(pendingIds)
        report(data.list || [])
        await fetchDeadLetters()
      } catch (error) {
        message.error(error instanceof Error ? error.message : '重投失败')
      } finally {
        replaying.value = false
      }
    },
  })
}

function askDelete(ids: string[]) {
  if (ids.length === 0) {
    message.warning('请先勾选要删除的记录')
    return
  }
  dialog.warning({
    title: '删除死信',
    content: `将永久删除 ${ids.length} 条死信记录。这只删失败快照本身：源数据、搜索索引与 outbox 里的消息都不受影响，删掉的记录也不会再被重投。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      deleting.value = true
      try {
        const data = await deleteDeadLetters(ids)
        message.success(`已删除 ${data?.deleted ?? ids.length} 条死信`)
        await fetchDeadLetters()
      } catch (error) {
        message.error(error instanceof Error ? error.message : '删除失败')
      } finally {
        deleting.value = false
      }
    },
  })
}

function report(results: { result: string; message: string }[]) {
  const counts = results.reduce<Record<string, number>>((acc, item) => {
    acc[item.result] = (acc[item.result] || 0) + 1
    return acc
  }, {})
  const summary = Object.entries(counts)
    .map(([result, count]) => `${replayResultLabel(result)} ${count}`)
    .join(' / ')
  if (counts.failed) {
    message.warning(`重投完成：${summary}`)
  } else {
    message.success(`重投完成：${summary || '没有记录'}`)
  }
  const problem = results.find((item) => item.result === 'unsupported' || item.result === 'failed')
  if (problem) {
    dialog.info({
      title: replayResultLabel(problem.result),
      content: problem.message || '后端未返回原因',
      positiveText: '知道了',
    })
  }
}

watch(
  () => route.query,
  (raw) => {
    if (syncingUrl) return
    const parsed = parseDeadLetterRouteQuery(raw as Record<string, unknown>)
    page.value = parsed.page
    limit.value = parsed.limit
    Object.assign(filters, parsed.filters)
    void fetchDeadLetters()
  },
)

onMounted(() => {
  void fetchDeadLetters()
})
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="dlq-card-title">
        <span>同步死信</span>
        <AdminInfoTip :text="dlqTipText" label="同步死信说明" />
      </div>
    </template>
    <template #header-extra>
      <div class="dlq-header-extra">
        <span class="admin-hint tabular-nums">共 {{ total }} 条</span>
        <NButton size="small" quaternary @click="jumpToReplay('')">回放日志</NButton>
      </div>
    </template>

    <div class="dlq-search-bar">
      <div class="dlq-search-row">
        <NInput
          v-model:value="filters.key"
          clearable
          data-role="dlq-key-input"
          class="dlq-input-key"
          aria-label="关键词检索死信"
          placeholder="关键词：任务 ID / 源表 / 目标键 / 错误码 / 错误信息"
          @keydown.enter="applySearch"
        />
        <NSelect
          v-model:value="filters.stream"
          :options="CDC_STREAM_OPTIONS"
          clearable
          placeholder="来源流"
          aria-label="按来源筛选"
          class="dlq-select-stream"
          @update:value="applySearch"
        />
        <NSelect
          v-model:value="filters.status"
          :options="statusOptions"
          clearable
          placeholder="状态"
          aria-label="按状态筛选"
          class="dlq-select-sm"
          @update:value="applySearch"
        />
        <NSelect
          v-model:value="filters.action"
          :options="CDC_ACTION_OPTIONS"
          clearable
          placeholder="动作"
          aria-label="按动作筛选"
          class="dlq-select-sm"
          @update:value="applySearch"
        />
        <div class="dlq-search-actions">
          <NButton type="primary" :loading="loading" data-role="dlq-search-submit" @click="applySearch">查询</NButton>
          <NButton secondary data-role="dlq-search-reset" @click="resetFilters">重置</NButton>
        </div>
      </div>

      <div class="dlq-search-row">
        <NInput
          v-model:value="filters.source_table"
          clearable
          class="dlq-input-sm"
          placeholder="源表名"
          @keydown.enter="applySearch"
        />
        <NInput
          v-model:value="filters.cdc_job_id"
          clearable
          class="dlq-input-sm"
          placeholder="CDC 任务 ID（前缀）"
          @keydown.enter="applySearch"
        />
        <NInput
          v-model:value="filters.error_code"
          clearable
          class="dlq-input-sm"
          placeholder="错误码"
          @keydown.enter="applySearch"
        />
        <NDatePicker
          v-model:formatted-value="dateRangeValue"
          type="datetimerange"
          value-format="yyyy-MM-dd HH:mm:ss"
          clearable
          class="dlq-date-range"
          start-placeholder="创建开始时间"
          end-placeholder="创建结束时间"
          @update:formatted-value="applySearch"
        />
      </div>
    </div>

    <div v-if="checked.length > 0" class="dlq-batch-bar">
      <span class="dlq-batch-count tabular-nums">已选 {{ checked.length }} 条</span>
      <NButton size="small" type="primary" :loading="replaying" data-role="dead-letter-replay-batch" @click="doReplay">
        重投选中
      </NButton>
      <NButton
        size="small"
        type="error"
        tertiary
        :loading="deleting"
        data-role="dead-letter-delete-batch"
        @click="askDelete(checked)"
      >
        删除选中
      </NButton>
    </div>

    <NDataTable
      v-model:checked-row-keys="checked"
      :columns="columns"
      :data="rows"
      :loading="loading"
      :bordered="false"
      :scroll-x="900"
      :row-key="(row: DeadLetterItem) => String(row.id)"
    />

    <div class="dlq-pagination">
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

    <NDrawer v-model:show="detailOpen" :width="560" placement="right">
      <NDrawerContent title="死信详情与载荷" closable>
        <NSpin :show="detailLoading">
          <template v-if="detailItem">
            <div class="dlq-drawer-bar">
              <NButton size="tiny" secondary @click="copyJobId(detailItem.cdc_job_id)">
                复制任务 ID: {{ detailItem.cdc_job_id }}
              </NButton>
              <NButton
                size="small"
                type="primary"
                secondary
                data-role="dead-letter-jump-replay"
                @click="jumpToReplay(detailItem.cdc_job_id)"
              >
                查看回放日志
              </NButton>
            </div>

            <div class="dlq-meta-grid">
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">ID</span>
                <span class="dlq-meta-value admin-mono">{{ detailItem.id }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">状态</span>
                <span class="dlq-meta-value">{{ deadLetterStatusLabel(detailItem.status) }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">来源流</span>
                <span class="dlq-meta-value">{{ streamLabel(detailItem.stream) }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">源表 · 动作</span>
                <span class="dlq-meta-value">{{ detailItem.source_table }} · {{ cdcActionLabel(detailItem.action) }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">目标键</span>
                <span class="dlq-meta-value admin-mono">{{ detailItem.target_key || '-' }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">重试次数</span>
                <span class="dlq-meta-value tabular-nums">{{ detailItem.retry_count }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">创建时间</span>
                <span class="dlq-meta-value tabular-nums">{{ formatDateTime(detailItem.created_at) }}</span>
              </div>
              <div class="dlq-meta-item">
                <span class="dlq-meta-label">更新时间</span>
                <span class="dlq-meta-value tabular-nums">{{ formatDateTime(detailItem.updated_at) }}</span>
              </div>
            </div>

            <div v-if="detailItem.error_code || detailItem.error_msg" class="dlq-detail-block">
              <div class="dlq-detail-block__title">失败原因</div>
              <pre class="dlq-pre dlq-pre--error">{{ [detailItem.error_code, detailItem.error_msg].filter(Boolean).join('\n') }}</pre>
            </div>

            <div class="dlq-detail-block">
              <div class="dlq-detail-block__title">事件载荷（payload_json）</div>
              <pre class="dlq-pre">{{ formatPrettyJson(detailItem.payload_json) }}</pre>
            </div>
          </template>
        </NSpin>
      </NDrawerContent>
    </NDrawer>
  </NCard>
</template>

<style scoped>
.dlq-card-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.dlq-header-extra {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.dlq-search-bar {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 14px;
}

.dlq-search-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.dlq-input-key {
  flex: 1 1 240px;
  min-width: 220px;
}

.dlq-input-sm {
  flex: 1 1 150px;
  min-width: 140px;
}

.dlq-select-stream {
  width: 172px;
}

.dlq-select-sm {
  width: 112px;
}

.dlq-date-range {
  width: 310px;
  max-width: 100%;
}

.dlq-search-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
}

.dlq-batch-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  margin-bottom: 12px;
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
}

.dlq-batch-count {
  font-size: 13px;
  color: var(--color-ink-muted);
  margin-right: 4px;
}

.dlq-cell-stack {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.dlq-cell-primary {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-ink);
}

.dlq-cell-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--color-ink-muted);
}

.dlq-ts {
  font-size: 12.5px;
  color: var(--color-ink-muted);
}

.dlq-row-actions {
  display: inline-flex;
  flex-wrap: nowrap;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
}

.dlq-row-actions :deep(.n-button) {
  padding: 0 6px;
}

.dlq-pagination {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.dlq-drawer-bar {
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

.dlq-meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 12px;
  margin-bottom: 14px;
}

.dlq-meta-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px 8px;
  background: var(--color-surface);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  min-width: 0;
}

.dlq-meta-label {
  font-size: 11.5px;
  color: var(--color-ink-muted);
}

.dlq-meta-value {
  font-size: 13px;
  color: var(--color-ink);
  word-break: break-all;
}

.dlq-detail-block {
  margin-top: 14px;
}

.dlq-detail-block__title {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-ink);
  margin-bottom: 6px;
}

.dlq-pre {
  margin: 0;
  padding: 10px 12px;
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-ink);
  overflow-x: auto;
  max-height: 320px;
  white-space: pre-wrap;
  word-break: break-word;
}

.dlq-pre--error {
  background: var(--color-danger-soft);
  border-color: var(--color-danger-line);
  color: var(--color-danger-ink);
}
</style>
