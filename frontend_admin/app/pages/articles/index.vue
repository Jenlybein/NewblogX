<script setup lang="ts">
import { computed, h, onMounted, ref, watch } from 'vue'
import { IconDots } from '@tabler/icons-vue'
import { NButton, NCard, NDataTable, NDropdown, NInput, NSpace, NTag, useDialog, useMessage } from 'naive-ui'
import type { DropdownOption } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import ForceDemoteModal from '~/components/articles/ForceDemoteModal.vue'
import {
  addArticleHotTop,
  deleteAdminArticles,
  getAdminHotTop,
  removeArticleHotTop,
  searchAdminArticles,
  setArticleAdminVisibility,
} from '~/services/admin'
import type { SearchArticleItem } from '~/types/api'
import { resolveArticleCoverSrc } from '~/utils/articleCover'
import {
  PUBLISH_DRAFT,
  PUBLISH_PENDING,
  PUBLISH_PUBLISHED,
  PUBLISH_REJECTED,
  isAdminHidden,
  isPendingReview,
  publishLabel,
  visibilityLabel,
} from '~/utils/articleLabels'
import { formatDateTime } from '~/utils/format'
import { HOT_TOP_LIMIT, hotTopIds } from '~/utils/hotTop'

type PublishFilter = 'all' | typeof PUBLISH_PUBLISHED | typeof PUBLISH_PENDING | typeof PUBLISH_DRAFT | typeof PUBLISH_REJECTED
type VisibilityFilter = 'all' | 'visible' | 'admin_hidden' | 'pending_review' | 'user_hidden'

const STATUS_FILTER_OPTIONS: Array<{ label: string; value: PublishFilter }> = [
  { label: '全部状态', value: 'all' },
  { label: '已发布', value: PUBLISH_PUBLISHED },
  { label: '待审核', value: PUBLISH_PENDING },
  { label: '草稿', value: PUBLISH_DRAFT },
  { label: '已驳回', value: PUBLISH_REJECTED },
]

const VISIBILITY_FILTER_OPTIONS: Array<{ label: string; value: VisibilityFilter }> = [
  { label: '全部可见性', value: 'all' },
  { label: '公开', value: 'visible' },
  { label: '后台隐藏', value: 'admin_hidden' },
  { label: '待可见', value: 'pending_review' },
  { label: '作者隐藏', value: 'user_hidden' },
]

const message = useMessage()
const dialog = useDialog()

// 「强制退回草稿」（票 481）：运营纠错用的那一个动作。
const demoteTarget = ref<{ id: string; title: string } | null>(null)
const demoteVisible = ref(false)

function openForceDemote(row: SearchArticleItem) {
  demoteTarget.value = { id: row.id, title: row.title }
  demoteVisible.value = true
}

const loading = ref(true)
const key = ref('')
const statusFilter = ref<PublishFilter>('all')
const visibilityFilter = ref<VisibilityFilter>('all')
const page = ref(1)
const limit = ref(10)
const total = ref(0)
const rows = ref<SearchArticleItem[]>([])

/**
 * 热门置顶的当前 ID 序列。
 * 状态来自 `/articles/hot-top/admin`，不是 ES 字段（ADR-0015 决策 5）。
 */
const hotTopIdList = ref<string[]>([])
const toppedIds = computed(() => new Set(hotTopIdList.value))
const hotTopTogglingId = ref('')
const busyRowId = ref('')

const visibleRows = computed(() => {
  if (visibilityFilter.value === 'all') return rows.value
  return rows.value.filter(row => (row.visibility_status || 'visible') === visibilityFilter.value)
})

const failedCoverSrcs = ref<Set<string>>(new Set())

function markCoverFailed(src: string) {
  if (!src) return
  const next = new Set(failedCoverSrcs.value)
  next.add(src)
  failedCoverSrcs.value = next
}

/**
 * 封面格（票 210）：紧凑 64×40（16:9），缺封面 / 加载失败只留一块空白——
 * 无文字、无纹理、对辅助技术隐藏，行高稳定在 ~60px。
 */
function renderArticleCover(row: SearchArticleItem) {
  const src = resolveArticleCoverSrc(row, failedCoverSrcs.value)

  return h(
    'div',
    { class: 'article-row-cover' },
    src
      ? [h('img', { src, alt: row.title, onError: () => markCoverFailed(src) })]
      : [h('div', { class: 'admin-article-cover__fallback', 'aria-hidden': 'true' })],
  )
}

function moreOptionsFor(row: SearchArticleItem): DropdownOption[] {
  const topped = toppedIds.value.has(row.id)
  const options: DropdownOption[] = [
    {
      label: topped ? '取消热门置顶' : '加入热门置顶',
      key: 'hot-top',
      disabled: hotTopTogglingId.value === row.id || busyRowId.value === row.id,
    },
  ]
  if (row.publish_status === PUBLISH_PUBLISHED) {
    options.push({
      label: '强制退回草稿',
      key: 'force-demote',
      disabled: busyRowId.value === row.id,
    })
  }
  options.push(
    { type: 'divider', key: 'd1' },
    {
      label: '删除文章',
      key: 'delete',
      disabled: busyRowId.value === row.id,
    },
  )
  return options
}

function handleMoreSelect(row: SearchArticleItem, action: string | number) {
  if (action === 'hot-top') {
    void toggleHotTop(row)
    return
  }
  if (action === 'force-demote') {
    openForceDemote(row)
    return
  }
  if (action === 'delete') {
    removeArticle(row)
  }
}

const columns = [
  {
    title: '文章',
    key: 'title',
    minWidth: 280,
    render: (row: SearchArticleItem) =>
      h('div', { class: 'article-row-main' }, [
        renderArticleCover(row),
        h('div', { class: 'min-w-0 flex-1' }, [
          h('strong', { class: 'block truncate text-sm font-semibold' }, row.title),
          h('span', { class: 'muted block truncate text-xs' }, row.abstract || '暂无摘要'),
        ]),
      ]),
  },
  {
    title: '作者',
    key: 'author',
    width: 110,
    ellipsis: { tooltip: true },
    render: (row: SearchArticleItem) => row.author?.nickname || '-',
  },
  {
    title: '状态',
    key: 'status',
    width: 170,
    render: (row: SearchArticleItem) => {
      const tags = [
        h(
          NTag,
          { size: 'small', bordered: false },
          { default: () => publishLabel(row.publish_status) },
        ),
        h(
          NTag,
          {
            size: 'small',
            bordered: false,
            type: isAdminHidden(row.visibility_status)
              ? 'error'
              : isPendingReview(row.visibility_status)
                ? 'warning'
                : 'success',
          },
          { default: () => visibilityLabel(row.visibility_status) },
        ),
      ]
      if (toppedIds.value.has(row.id)) {
        tags.push(
          h(
            NTag,
            { size: 'small', type: 'info', bordered: false },
            { default: () => '已置顶' },
          ),
        )
      }
      return h('div', { class: 'article-status-tags' }, tags)
    },
  },
  {
    title: '更新时间',
    key: 'updated_at',
    width: 150,
    render: (row: SearchArticleItem) => h('span', { class: 'muted text-xs tabular-nums' }, formatDateTime(row.updated_at)),
  },
  {
    title: '操作',
    key: 'actions',
    width: 150,
    render: (row: SearchArticleItem) => {
      const rowBusy = busyRowId.value === row.id || hotTopTogglingId.value === row.id
      return h(NSpace, { size: 6, align: 'center', wrap: false }, {
        default: () => [
          isPendingReview(row.visibility_status)
            ? h(
                NButton,
                {
                  size: 'small',
                  tertiary: true,
                  disabled: true,
                  title: '等模型合规判定；判 clean 自动公开，判存疑/失败自动转人工审核',
                },
                { default: () => '待判定' },
              )
            : h(
                NButton,
                {
                  size: 'small',
                  tertiary: true,
                  loading: busyRowId.value === row.id,
                  disabled: rowBusy && busyRowId.value !== row.id,
                  type: isAdminHidden(row.visibility_status) ? 'primary' : 'warning',
                  onClick: () => toggleVisibility(row),
                },
                { default: () => (isAdminHidden(row.visibility_status) ? '恢复' : '隐藏') },
              ),
          h(
            NDropdown,
            {
              trigger: 'click',
              placement: 'bottom-end',
              options: moreOptionsFor(row),
              onSelect: (action: string | number) => handleMoreSelect(row, action),
            },
            {
              default: () =>
                h(
                  NButton,
                  {
                    size: 'small',
                    quaternary: true,
                    circle: true,
                    loading: hotTopTogglingId.value === row.id,
                    disabled: busyRowId.value === row.id,
                    'aria-label': `更多操作：${row.title}`,
                    'data-role': `article-more-${row.id}`,
                  },
                  { icon: () => h(IconDots, { size: 16, 'aria-hidden': 'true' }) },
                ),
            },
          ),
        ],
      })
    },
  },
]

let refreshSeq = 0

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await searchAdminArticles({
      page: page.value,
      limit: limit.value,
      key: key.value.trim() || undefined,
      status: statusFilter.value === 'all' ? undefined : statusFilter.value,
    })
    if (seq !== refreshSeq) return
    rows.value = data.list
    total.value = data.pagination.total || 0
  } catch {
    if (seq === refreshSeq) message.error('文章列表加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function search() {
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
}

function selectStatus(next: PublishFilter) {
  if (statusFilter.value === next) return
  statusFilter.value = next
  search()
}

async function refreshHotTop() {
  try {
    const data = await getAdminHotTop()
    hotTopIdList.value = hotTopIds(data.list || [])
  } catch {
    hotTopIdList.value = []
  }
}

async function toggleHotTop(row: SearchArticleItem) {
  if (hotTopTogglingId.value) return

  const topped = toppedIds.value.has(row.id)
  if (!topped && hotTopIdList.value.length >= HOT_TOP_LIMIT) {
    message.warning(`热门置顶最多 ${HOT_TOP_LIMIT} 条，请先到「热门置顶」页移除一条`)
    return
  }

  hotTopTogglingId.value = row.id
  try {
    if (topped) {
      await removeArticleHotTop(row.id)
    } else {
      await addArticleHotTop(row.id)
    }
    await refreshHotTop()
    message.success(topped ? '已取消热门置顶' : '已加入热门置顶，可在「热门置顶」页调整顺序')
  } catch (error) {
    message.error(error instanceof Error ? `操作失败：${error.message}` : '操作失败，请稍后重试')
  } finally {
    hotTopTogglingId.value = ''
  }
}

function toggleVisibility(row: SearchArticleItem) {
  const next = isAdminHidden(row.visibility_status) ? 'show' : 'hide'
  dialog.warning({
    title: next === 'hide' ? '隐藏文章' : '恢复文章',
    content: `确认${next === 'hide' ? '隐藏' : '恢复'}「${row.title}」？`,
    positiveText: '确认',
    negativeText: '取消',
    async onPositiveClick() {
      busyRowId.value = row.id
      try {
        await setArticleAdminVisibility(row.id, next)
        message.success('操作已完成')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `操作失败：${error.message}` : '操作失败，请稍后重试')
      } finally {
        busyRowId.value = ''
      }
    },
  })
}

function removeArticle(row: SearchArticleItem) {
  dialog.error({
    title: '删除文章',
    content: `确认删除「${row.title}」？删除后文章将不再展示，相关作者统计也会回退。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      busyRowId.value = row.id
      try {
        await deleteAdminArticles([row.id])
        message.success('删除成功')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `删除失败：${error.message}` : '删除失败，请稍后重试')
      } finally {
        busyRowId.value = ''
      }
    },
  })
}

watch(page, refresh)
onMounted(() => {
  void refresh()
  void refreshHotTop()
})
</script>

<template>
  <NCard class="admin-card">
    <div class="articles-toolbar">
      <div class="articles-toolbar__search">
        <NInput
          v-model:value="key"
          class="articles-toolbar__input"
          placeholder="搜索文章标题、摘要、作者"
          clearable
          @keyup.enter="search"
          @clear="search" />
        <NButton type="primary" :loading="loading" @click="search">搜索</NButton>
        <AdminInfoTip
          text="发布态筛选走服务端查询；可见性筛选作用于当前页结果。更多菜单内支持热门置顶、强制退回草稿与删除。"
          label="文章列表操作说明" />
        <span class="articles-toolbar__count tabular-nums">
          共 {{ total }} 篇<template v-if="visibilityFilter !== 'all'"> · 本页匹配 {{ visibleRows.length }} 篇</template>
        </span>
      </div>

      <div class="articles-toolbar__chips">
        <div class="articles-chip-group" role="group" aria-label="发布状态筛选">
          <button
            v-for="item in STATUS_FILTER_OPTIONS"
            :key="String(item.value)"
            type="button"
            class="articles-chip"
            :class="{ 'articles-chip--active': statusFilter === item.value }"
            :aria-pressed="statusFilter === item.value"
            :data-role="`article-status-filter-${item.value}`"
            @click="selectStatus(item.value)">
            {{ item.label }}
          </button>
        </div>

        <div class="articles-chip-group" role="group" aria-label="可见性筛选">
          <button
            v-for="item in VISIBILITY_FILTER_OPTIONS"
            :key="item.value"
            type="button"
            class="articles-chip"
            :class="{ 'articles-chip--active': visibilityFilter === item.value }"
            :aria-pressed="visibilityFilter === item.value"
            :data-role="`article-visibility-filter-${item.value}`"
            @click="visibilityFilter = item.value">
            {{ item.label }}
          </button>
        </div>
      </div>
    </div>

    <NDataTable
      :columns="columns"
      :data="visibleRows"
      :loading="loading"
      :row-key="(row: SearchArticleItem) => row.id"
      :scroll-x="860"
      :pagination="{ page, pageSize: limit, itemCount: total, onUpdatePage: (next: number) => (page = next) }"
      :bordered="false" />

    <ForceDemoteModal
      v-if="demoteTarget"
      v-model:show="demoteVisible"
      :article-id="demoteTarget.id"
      :article-title="demoteTarget.title"
      @done="refresh" />
  </NCard>
</template>

<style scoped>
.articles-toolbar {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.articles-toolbar__search {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.articles-toolbar__input {
  width: min(100%, 360px);
}

.articles-toolbar__count {
  margin-left: auto;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.articles-toolbar__chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
}

.articles-chip-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
}

.articles-chip {
  padding: 0.25rem 0.625rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  background: var(--color-surface);
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.4;
  cursor: pointer;
  transition:
    border-color var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .articles-chip:hover {
    border-color: var(--color-line-strong);
    color: var(--color-ink);
  }
}

.articles-chip:active {
  transform: scale(0.97);
}

.articles-chip--active {
  border-color: var(--color-ink);
  background: var(--color-ink);
  color: var(--color-on-strong);
}

:deep(.article-row-main) {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  min-width: 0;
}

:deep(.article-row-cover) {
  width: 64px;
  height: 40px;
  flex: 0 0 64px;
  overflow: hidden;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
}

:deep(.article-row-cover img) {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

:deep(.article-status-tags) {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25rem;
}
</style>
