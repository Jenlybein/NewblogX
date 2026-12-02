<script setup lang="ts">
/**
 * 审核 → 关键词风险（`/review/content-filter`）：单卡精简布局 + 6 列零溢出 + 抽屉闭环处置。
 *
 * 内容动作按文本面换文案（见 utils/contentFilterRisk.ts 的 CONTENT_FILTER_SURFACE_ACTIONS）：
 * 昵称 / 简介为「重置资料」，私信禁用删除；账号动作（禁言 / 封禁）处罚落在账号上。
 */
import { computed, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  NButton,
  NCard,
  NDataTable,
  NDatePicker,
  NDescriptions,
  NDescriptionsItem,
  NDrawer,
  NDrawerContent,
  NEmpty,
  NInput,
  NInputNumber,
  NPopconfirm,
  NSelect,
  NSpace,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { getContentFilterHits, handleContentFilterHit, handleContentFilterHits } from '~/services/admin'
import type { ContentFilterHitItem, ContentFilterHitSnippet, ContentFilterTopUser } from '~/types/api'
import {
  CONTENT_FILTER_MUTE_DAYS_DEFAULT,
  CONTENT_FILTER_MUTE_DAYS_MAX,
  CONTENT_FILTER_MUTE_DAYS_MIN,
  CONTENT_FILTER_STATUS_OPTIONS,
  CONTENT_FILTER_SURFACE_ACTIONS,
  CONTENT_FILTER_SURFACE_OPTIONS,
  contentFilterActionLabel,
  contentFilterCategoryLabel,
  contentFilterStatusLabel,
  contentFilterStatusTagType,
  contentFilterSurfaceLabel,
  contentFilterTierMeta,
  splitContentFilterSnippet,
} from '~/utils/contentFilterRisk'
import { formatDateTime, shortId } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const page = ref(1)
const limit = ref(10)
const total = ref(0)
const surface = ref<string | null>(null)
const status = ref<string | null>('pending')
const userId = ref('')
const word = ref('')
const dateRange = ref<[number, number] | null>(null)

function toDay(ms: number): string {
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

const rows = ref<ContentFilterHitItem[]>([])
const detailRow = ref<ContentFilterHitItem | null>(null)
const detailOpen = ref(false)
const topUsers = ref<ContentFilterTopUser[]>([])
const checkedKeys = ref<string[]>([])
const handling = ref(false)
const note = ref('')
const muteDays = ref(CONTENT_FILTER_MUTE_DAYS_DEFAULT)

const surfaceOptions = CONTENT_FILTER_SURFACE_OPTIONS.map(option => ({ ...option }))
const statusOptions = CONTENT_FILTER_STATUS_OPTIONS.map(option => ({ ...option }))

function openDetail(row: ContentFilterHitItem) {
  detailRow.value = row
  detailOpen.value = true
}

function contentLink(row: ContentFilterHitItem): { label: string; href: string } | null {
  const id = String(row.content_id || '')
  if (!id) return null
  switch (row.surface) {
    case 'article':
      return { label: '打开文章', href: `/article/${id}` }
    case 'collection':
      return { label: '打开合集', href: `/collections/${id}` }
    case 'nickname':
    case 'username':
    case 'abstract':
      return { label: '打开用户主页', href: `/users/${String(row.user_id || '')}` }
    default:
      return null
  }
}

function actionMeta(row: ContentFilterHitItem) {
  return CONTENT_FILTER_SURFACE_ACTIONS[row.surface] ?? { deleteLabel: '删除内容', deletable: true }
}

const detailActionMeta = computed(() => (detailRow.value ? actionMeta(detailRow.value) : null))

function hitMarkClass(tier?: string | null) {
  return tier === 'block' ? 'risk-hit risk-hit--block' : 'risk-hit risk-hit--watch'
}

/** 列表上下文预览：只取前两条片段，按档位保留拦截红 / 观察黄高亮。 */
function renderSnippet(tier: string, snippet: ContentFilterHitSnippet) {
  const { before, hit, after } = splitContentFilterSnippet(snippet.text, snippet.start, snippet.end)
  return h('div', { class: 'risk-snippet-line' }, [
    before,
    h('mark', { class: hitMarkClass(tier) }, hit),
    after,
  ])
}

const columns = [
  {
    type: 'selection' as const,
    width: 40,
    disabled: (row: ContentFilterHitItem) => row.status !== 'pending',
  },
  {
    title: '对象与用户',
    key: 'content_id',
    width: 165,
    render: (row: ContentFilterHitItem) =>
      h('div', { class: 'risk-cell-stack' }, [
        h('div', { class: 'risk-cell-inline' }, [
          h(NTag, { size: 'tiny', bordered: false, type: 'info' }, {
            default: () => contentFilterSurfaceLabel(row.surface),
          }),
          h('span', { class: 'font-mono text-xs' }, `#${shortId(row.content_id)}`),
        ]),
        h('div', { class: 'risk-cell-sub', title: row.user_id }, row.user_nickname || shortId(row.user_id)),
      ]),
  },
  {
    title: '命中词与上下文',
    key: 'words',
    minWidth: 260,
    render: (row: ContentFilterHitItem) => {
      const snippets = (row.words || [])
        .flatMap(w => (w.snippets || []).map(snippet => ({ tier: w.tier, snippet })))
        .slice(0, 2)
      return h('div', { class: 'risk-cell-stack' }, [
        h(NSpace, { size: 4, wrap: true }, {
          default: () =>
            (row.words || []).map((w) => {
              const meta = contentFilterTierMeta(w.tier)
              return h(NTag, { size: 'tiny', bordered: false, type: meta.type }, {
                default: () => `${w.word} · ${contentFilterCategoryLabel(w.category)}`,
              })
            }),
        }),
        ...snippets.map(item => renderSnippet(item.tier, item.snippet)),
      ])
    },
  },
  {
    title: '状态',
    key: 'status',
    width: 120,
    render: (row: ContentFilterHitItem) =>
      h('div', { class: 'risk-cell-stack' }, [
        h(NTag, { size: 'small', bordered: false, type: contentFilterStatusTagType(row.status) }, {
          default: () => contentFilterStatusLabel(row.status),
        }),
        h(
          'span',
          { class: 'risk-cell-sub tabular-nums' },
          `${row.surface === 'nickname' || row.surface === 'username' ? '已拒写入' : '已替换'} · ${row.hit_count} 处`,
        ),
      ]),
  },
  {
    title: '时间',
    key: 'created_at',
    width: 145,
    render: (row: ContentFilterHitItem) =>
      h('span', { class: 'text-xs tabular-nums' }, formatDateTime(row.created_at)),
  },
  {
    title: '操作',
    key: 'actions',
    width: 130,
    render: (row: ContentFilterHitItem) => {
      if (row.status !== 'pending') {
        return h(
          NButton,
          { size: 'tiny', quaternary: true, onClick: () => openDetail(row) },
          { default: () => '查看' },
        )
      }
      return h(NSpace, { size: 6, wrap: false }, {
        default: () => [
          h(
            NButton,
            { size: 'tiny', type: 'primary', tertiary: true, onClick: () => openDetail(row) },
            { default: () => '处置' },
          ),
          h(
            NPopconfirm,
            { onPositiveClick: () => handleOne(row, 'ignore') },
            {
              trigger: () => h(NButton, { size: 'tiny', quaternary: true, disabled: handling.value }, { default: () => '放行' }),
              default: () => '确认把这条标记为误报并放行？内容将保持原样。',
            },
          ),
        ],
      })
    },
  },
]

function actionSuccessText(action: 'delete' | 'ignore' | 'ban' | 'mute'): string {
  if (action === 'delete') return '已删除命中的内容'
  if (action === 'ignore') return '已放行（标记为误报）'
  if (action === 'ban') return '账号已封禁（登录与发布都被拦）'
  return `账号已禁言 ${muteDays.value} 天（到期自动恢复）`
}

async function handleOne(row: ContentFilterHitItem, action: 'delete' | 'ignore' | 'ban' | 'mute') {
  handling.value = true
  try {
    const got = await handleContentFilterHit(row.id, {
      action,
      mute_days: action === 'mute' ? muteDays.value : undefined,
      note: note.value.trim() || undefined,
    })
    if (got.already_handled) {
      message.info('这条记录已被处置过，未重复执行')
    } else {
      message.success(actionSuccessText(action))
    }
    if (detailRow.value?.id === row.id) {
      detailOpen.value = false
      detailRow.value = null
    }
    await refresh()
  } catch (error) {
    message.error(error instanceof Error
      ? `${contentFilterActionLabel(action)}失败：${error.message}`
      : `${contentFilterActionLabel(action)}失败，请稍后重试`)
  } finally {
    handling.value = false
  }
}

function handleSelected(action: 'delete' | 'ignore') {
  if (checkedKeys.value.length === 0) {
    message.warning('先勾选要处置的记录')
    return
  }
  const count = checkedKeys.value.length
  const ids = [...checkedKeys.value]
  dialog.warning({
    title: action === 'delete' ? '确认批量删除内容' : '确认批量放行',
    content:
      action === 'delete'
        ? `确认删除已选的 ${count} 条命中内容？原文已被替换成 *，删除不可恢复。`
        : `确认把已选的 ${count} 条记录标记为误报并放行？内容将保持原样。`,
    positiveText: action === 'delete' ? '确认删除' : '确认放行',
    negativeText: '取消',
    async onPositiveClick() {
      handling.value = true
      try {
        const got = await handleContentFilterHits({
          ids,
          action,
          note: note.value.trim() || undefined,
        })
        const failed = got.results.filter(item => !item.ok)
        if (failed.length === 0) {
          message.success(`已处置 ${got.results.length} 条`)
        } else {
          message.warning(`成功 ${got.results.length - failed.length} 条，失败 ${failed.length} 条：${failed[0]!.message}`)
        }
        checkedKeys.value = []
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `批量处置失败：${error.message}` : '批量处置失败')
      } finally {
        handling.value = false
      }
    },
  })
}

let refreshSeq = 0
let filterTimer: ReturnType<typeof setTimeout> | null = null

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await getContentFilterHits({
      page: page.value,
      limit: limit.value,
      surface: surface.value || undefined,
      status: status.value || undefined,
      user_id: userId.value.trim() || undefined,
      word: word.value.trim() || undefined,
      start_at: dateRange.value ? toDay(dateRange.value[0]) : undefined,
      end_at: dateRange.value ? toDay(dateRange.value[1]) : undefined,
    })
    if (seq !== refreshSeq) return
    rows.value = data.list
    topUsers.value = data.top_users
    total.value = data.count
  } catch {
    if (seq === refreshSeq) message.error('关键词风险加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function filterByUser(user: ContentFilterTopUser) {
  userId.value = userId.value === user.user_id ? '' : user.user_id
}

function resetFilters() {
  if (filterTimer) {
    clearTimeout(filterTimer)
    filterTimer = null
  }
  surface.value = null
  status.value = 'pending'
  userId.value = ''
  word.value = ''
  dateRange.value = null
  checkedKeys.value = []
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
}

function applyFilterChange() {
  checkedKeys.value = []
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
}

watch([page, limit], () => {
  checkedKeys.value = []
  void refresh()
})
watch([surface, status, dateRange], applyFilterChange)
watch([userId, word], () => {
  if (filterTimer) clearTimeout(filterTimer)
  filterTimer = setTimeout(() => {
    filterTimer = null
    applyFilterChange()
  }, 300)
})

onBeforeUnmount(() => {
  if (filterTimer) clearTimeout(filterTimer)
})

onMounted(refresh)
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="risk-head">
        <div class="risk-head__title-line">
          <span class="risk-head__title">关键词风险</span>
          <AdminInfoTip
            label="关键词风险处置规则"
            :max-width="340"
            text="删除不可逆（原文已被替换为 *）；昵称/简介的「重置资料」会重置昵称并清空简介；私信无删除入口只能放行。封禁立即禁用账号且不自动恢复；禁言仅拦发布动作，到期自动恢复。命中词与上下文不外泄到公开端点。"
          />
          <NTag size="small" :bordered="false" class="tabular-nums">共 {{ total }} 条</NTag>
        </div>
        <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
      </div>
    </template>

    <!-- 近 90 天高频命中用户轻芯片条 -->
    <div v-if="topUsers.length > 0" class="risk-top-users" data-role="risk-top-users">
      <span class="risk-top-users__label">高频用户</span>
      <div class="risk-top-users__chips">
        <NButton
          v-for="user in topUsers"
          :key="user.user_id"
          size="tiny"
          secondary
          round
          :type="userId === user.user_id ? 'primary' : 'default'"
          @click="filterByUser(user)"
        >
          {{ user.user_nickname || shortId(user.user_id) }} · {{ user.hit_count }} 处
        </NButton>
      </div>
    </div>

    <!-- 紧凑筛选栏 -->
    <div class="risk-filters">
      <NSelect
        v-model:value="status"
        :options="statusOptions"
        size="small"
        clearable
        placeholder="全部状态"
        class="risk-filter-select"
      />
      <NSelect
        v-model:value="surface"
        :options="surfaceOptions"
        size="small"
        clearable
        placeholder="全部文本面"
        class="risk-filter-select"
      />
      <NInput
        v-model:value="word"
        size="small"
        placeholder="按命中词筛选"
        clearable
        class="risk-filter-input"
        data-role="risk-word"
      />
      <NInput
        v-model:value="userId"
        size="small"
        placeholder="按用户 ID 筛选"
        clearable
        class="risk-filter-input"
      />
      <NDatePicker
        v-model:value="dateRange"
        size="small"
        type="daterange"
        clearable
        class="risk-date-picker"
        data-role="risk-date-range"
      />
      <NButton size="small" quaternary @click="resetFilters">重置</NButton>
    </div>

    <!-- 上下文批量处置条：仅在勾选待处理行时出现 -->
    <div v-if="checkedKeys.length > 0" class="risk-batch-bar" data-role="risk-batch-bar">
      <span class="risk-batch-bar__count tabular-nums">已选 {{ checkedKeys.length }} 条</span>
      <NInput
        v-model:value="note"
        size="small"
        placeholder="批量处置备注（可选，最多 200 字）"
        maxlength="200"
        class="risk-batch-bar__note"
      />
      <NSpace :size="8">
        <NButton size="small" type="error" secondary :loading="handling" @click="handleSelected('delete')">
          删除内容
        </NButton>
        <NButton size="small" secondary :loading="handling" @click="handleSelected('ignore')">
          放行
        </NButton>
        <NButton size="small" quaternary :disabled="handling" @click="checkedKeys = []">取消选择</NButton>
      </NSpace>
    </div>

    <NEmpty
      v-if="!loading && rows.length === 0"
      class="py-10"
      description="没有符合条件的命中记录"
    />
    <NDataTable
      v-else
      v-model:checked-row-keys="checkedKeys"
      :row-key="(row: ContentFilterHitItem) => row.id"
      :columns="columns"
      :data="rows"
      :loading="loading"
      :scroll-x="860"
      :pagination="{
        page,
        pageSize: limit,
        itemCount: total,
        showSizePicker: true,
        pageSizes: [10, 20, 50],
        onUpdatePage: (next: number) => (page = next),
        onUpdatePageSize: (size: number) => {
          limit = size
          page = 1
        },
      }"
      :bordered="false"
    />
  </NCard>

  <!-- 右侧详情与闭环处置抽屉 -->
  <NDrawer v-model:show="detailOpen" placement="right" style="width: min(560px, 100vw)">
    <NDrawerContent v-if="detailRow" title="命中详情与处置" closable>
      <NDescriptions :column="1" label-placement="left" bordered size="small">
        <NDescriptionsItem label="时间">
          {{ formatDateTime(String(detailRow.created_at || '')) }}
        </NDescriptionsItem>
        <NDescriptionsItem label="文本面">
          {{ contentFilterSurfaceLabel(detailRow.surface) }}
        </NDescriptionsItem>
        <NDescriptionsItem label="用户">
          {{ detailRow.user_nickname || '（无昵称）' }} · <span class="font-mono text-xs">{{ detailRow.user_id }}</span>
        </NDescriptionsItem>
        <NDescriptionsItem label="内容 ID">
          <span class="font-mono text-xs">{{ detailRow.content_id || '-' }}</span>
        </NDescriptionsItem>
        <NDescriptionsItem label="命中处数">
          {{ detailRow.hit_count }}
        </NDescriptionsItem>
        <NDescriptionsItem label="状态">
          <NTag size="small" :bordered="false" :type="contentFilterStatusTagType(detailRow.status)">
            {{ contentFilterStatusLabel(detailRow.status) }}
          </NTag>
        </NDescriptionsItem>
        <NDescriptionsItem label="落库结果">
          {{ detailRow.surface === 'nickname' || detailRow.surface === 'username' ? '改名被拒（未写入）' : '文本已打星入库' }}
        </NDescriptionsItem>
        <NDescriptionsItem label="处置痕迹">
          <template v-if="detailRow.handled_at">
            {{ detailRow.handler_id ? `管理员 ${shortId(detailRow.handler_id)}` : '已处置' }}
            · {{ formatDateTime(String(detailRow.handled_at)) }}
            <template v-if="detailRow.note">：{{ detailRow.note }}</template>
          </template>
          <template v-else>未处置</template>
        </NDescriptionsItem>
      </NDescriptions>

      <div class="mt-3">
        <a
          v-if="contentLink(detailRow)"
          :href="contentLink(detailRow)!.href"
          target="_blank"
          rel="noopener noreferrer"
          class="risk-drawer__link"
        >
          {{ contentLink(detailRow)!.label }} ↗
        </a>
        <span v-else class="text-xs muted">该文本面没有独立页面（评论 / 私信）</span>
      </div>

      <h4 class="risk-drawer__section-title">
        命中词明细（{{ (detailRow.words || []).length }}）
      </h4>
      <div v-for="hitWord in detailRow.words || []" :key="hitWord.word" class="risk-drawer__word-block">
        <NSpace :size="6" align="center">
          <NTag size="small" :type="contentFilterTierMeta(hitWord.tier).type">
            {{ hitWord.word }}
          </NTag>
          <span class="text-xs muted">
            {{ contentFilterTierMeta(hitWord.tier).label }} · {{ contentFilterCategoryLabel(hitWord.category) }}
          </span>
        </NSpace>
        <div
          v-for="(snippet, i) in hitWord.snippets || []"
          :key="i"
          class="risk-drawer__snippet"
        >
          <template
            v-for="(parts, partIdx) in [splitContentFilterSnippet(snippet.text || '', snippet.start ?? 0, snippet.end ?? 0)]"
            :key="partIdx"
          >
            …{{ parts.before }}<mark :class="hitMarkClass(hitWord.tier)">{{ parts.hit }}</mark>{{ parts.after }}…
          </template>
        </div>
      </div>

      <!-- 待处理记录：在抽屉内直接填写备注与禁言天数 -->
      <div v-if="detailRow.status === 'pending'" class="risk-drawer__disposal">
        <h4 class="risk-drawer__section-title">处置参数</h4>
        <div class="risk-drawer__inputs">
          <NInput
            v-model:value="note"
            size="small"
            placeholder="处置备注（可选，最多 200 字，用于事后追溯）"
            maxlength="200"
            show-count
          />
          <div class="risk-drawer__mute-row">
            <span class="text-xs muted">禁言天数（1–365 天）</span>
            <NInputNumber
              v-model:value="muteDays"
              size="small"
              :min="CONTENT_FILTER_MUTE_DAYS_MIN"
              :max="CONTENT_FILTER_MUTE_DAYS_MAX"
              :step="1"
              class="w-28"
            />
          </div>
        </div>
      </div>

      <template v-if="detailRow.status === 'pending' && detailActionMeta" #footer>
        <div class="risk-drawer__footer">
          <NPopconfirm @positive-click="handleOne(detailRow, 'ignore')">
            <template #trigger>
              <NButton size="small" secondary :disabled="handling">放行</NButton>
            </template>
            确认把这条标记为误报并放行？内容将保持原样。
          </NPopconfirm>

          <NPopconfirm @positive-click="handleOne(detailRow, 'delete')">
            <template #trigger>
              <NButton
                size="small"
                type="error"
                secondary
                :disabled="!detailActionMeta.deletable || handling"
              >
                {{ detailActionMeta.deleteLabel }}
              </NButton>
            </template>
            {{
              detailActionMeta.deletable
                ? `确认「${detailActionMeta.deleteLabel}」？原文已被替换成 *，不可恢复。`
                : '私信没有可删除的内容，请改用「放行」。'
            }}
          </NPopconfirm>

          <NPopconfirm @positive-click="handleOne(detailRow, 'mute')">
            <template #trigger>
              <NButton size="small" type="warning" secondary :disabled="handling">
                禁言 {{ muteDays }} 天
              </NButton>
            </template>
            确认禁言该用户「{{ detailRow.user_nickname || shortId(detailRow.user_id) }}」{{ muteDays }} 天？到期自动恢复。
          </NPopconfirm>

          <NPopconfirm @positive-click="handleOne(detailRow, 'ban')">
            <template #trigger>
              <NButton size="small" type="error" :disabled="handling">封禁</NButton>
            </template>
            确认封禁该用户「{{ detailRow.user_nickname || shortId(detailRow.user_id) }}」？封禁后登录与发布都被拦且不自动恢复。
          </NPopconfirm>
        </div>
      </template>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.risk-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.risk-head__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.risk-head__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.risk-top-users {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.875rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.risk-top-users__label {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-weight: 500;
  white-space: nowrap;
}

.risk-top-users__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
}

.risk-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.875rem;
}

.risk-filter-select {
  width: 132px;
  max-width: 100%;
}

.risk-filter-input {
  width: 148px;
  max-width: 100%;
}

.risk-date-picker {
  width: 240px;
  max-width: 100%;
}

.risk-batch-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.625rem;
  margin-bottom: 0.875rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.risk-batch-bar__count {
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 500;
}

.risk-batch-bar__note {
  width: 260px;
  max-width: 100%;
}

.risk-cell-stack {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  min-width: 0;
}

.risk-cell-inline {
  display: flex;
  align-items: center;
  gap: 0.375rem;
}

.risk-cell-sub {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.risk-snippet-line {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.45;
  word-break: break-all;
}

/* 保留拦截词(红)与观察词(黄)双档区分。 */
.risk-hit {
  padding: 0 2px;
  border-radius: var(--radius-sm);
}

.risk-hit--block {
  background: var(--color-danger-soft);
  color: var(--color-danger-ink);
}

.risk-hit--watch {
  background: var(--color-highlight);
  color: var(--color-ink);
}

.risk-drawer__link {
  color: var(--color-link);
  font-size: 0.8125rem;
  text-decoration: none;
}

@media (hover: hover) and (pointer: fine) {
  .risk-drawer__link:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.risk-drawer__section-title {
  margin: 1rem 0 0.5rem;
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
}

.risk-drawer__word-block {
  margin-bottom: 0.75rem;
  padding: 0.625rem 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.risk-drawer__snippet {
  margin-top: 0.375rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.55;
  word-break: break-all;
}

.risk-drawer__disposal {
  margin-top: 1rem;
  padding-top: 0.75rem;
  border-top: 1px solid var(--color-line-faint);
}

.risk-drawer__inputs {
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
}

.risk-drawer__mute-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.risk-drawer__footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 0.5rem;
}
</style>
