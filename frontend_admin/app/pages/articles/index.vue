<script setup lang="ts">
import { h } from 'vue'
import { NButton, NCard, NDataTable, NInput, NSpace, NTag, useDialog, useMessage } from 'naive-ui'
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
import { PUBLISH_PUBLISHED, isAdminHidden, isPendingReview, publishLabel, visibilityLabel } from '~/utils/articleLabels'
import { formatDateTime } from '~/utils/format'
import { HOT_TOP_LIMIT, hotTopIds } from '~/utils/hotTop'
import ForceDemoteModal from '~/components/articles/ForceDemoteModal.vue'

const message = useMessage()
const dialog = useDialog()

// 「强制退回草稿」（票 481）：运营纠错用的那一个动作。列表里放入口是因为
// 出问题的时候运营就在这张表里找文章 —— 让他在别处改状态是把动作藏起来。
const demoteTarget = ref<{ id: string, title: string } | null>(null)
const demoteVisible = ref(false)

function openForceDemote(row: SearchArticleItem) {
  demoteTarget.value = { id: row.id, title: row.title }
  demoteVisible.value = true
}
const loading = ref(true)
const key = ref('')
const page = ref(1)
const limit = ref(10)
const total = ref(0)
const rows = ref<SearchArticleItem[]>([])
/**
 * 热门置顶的当前 ID 序列。
 *
 * **状态来自 `/articles/hot-top/admin`，不是 ES 字段**（ADR-0015 决策 5：热门置顶不进 ES、
 * 也不依赖任何 ES 派生字段）。失效项也算「已置顶」——置顶行还在，只是首页不展示。
 */
const hotTopIdList = ref<string[]>([])
const toppedIds = computed(() => new Set(hotTopIdList.value))
const hotTopTogglingId = ref('')

/**
 * 已经加载失败过的封面地址：坏链接退化成空白，而不是留一块碎图标。
 * 键是裁剪后的地址（与真正发出去的请求一致），换图后新地址自然重新尝试。
 */
const failedCoverSrcs = ref<Set<string>>(new Set())

function markCoverFailed(src: string) {
  if (!src) return
  const next = new Set(failedCoverSrcs.value)
  next.add(src)
  failedCoverSrcs.value = next
}

/**
 * 封面格（票 210）：有可用封面就显示图，缺封面 / 加载失败只留一块空白——
 * 无文字、无纹理、对辅助技术隐藏；盒尺寸仍是 `.admin-cover` 的 80×112，行高不跳。
 */
function renderArticleCover(row: SearchArticleItem) {
  const src = resolveArticleCoverSrc(row, failedCoverSrcs.value)

  return h(
    'div',
    { class: 'admin-cover admin-article-cover' },
    src
      ? [h('img', { src, alt: row.title, onError: () => markCoverFailed(src) })]
      : [h('div', { class: 'admin-article-cover__fallback', 'aria-hidden': 'true' })],
  )
}

const columns = [
  {
    title: '文章',
    key: 'title',
    minWidth: 280,
    render: (row: SearchArticleItem) =>
      h('div', { class: 'flex items-center gap-3' }, [
        renderArticleCover(row),
        h('div', { class: 'min-w-0' }, [
          h('strong', { class: 'block truncate' }, row.title),
          h('span', { class: 'muted text-xs line-clamp-2' }, row.abstract || '暂无摘要'),
        ]),
      ]),
  },
  {
    title: '作者',
    key: 'author',
    width: 150,
    render: (row: SearchArticleItem) => row.author?.nickname || '-',
  },
  {
    title: '发布态',
    key: 'publish_status',
    width: 110,
    render: (row: SearchArticleItem) => h(NTag, { size: 'small' }, { default: () => publishLabel(row.publish_status) }),
  },
  {
    title: '可见性',
    key: 'visibility_status',
    width: 120,
    render: (row: SearchArticleItem) =>
      h(
        NTag,
        {
          size: 'small',
          // 待可见是"中间态"：既不是公开（success），也不是被后台压下（error）。
          type: isAdminHidden(row.visibility_status)
            ? 'error'
            : isPendingReview(row.visibility_status)
              ? 'warning'
              : 'success',
        },
        { default: () => visibilityLabel(row.visibility_status) },
      ),
  },
  {
    title: '热门置顶',
    key: 'hot_top',
    width: 110,
    render: (row: SearchArticleItem) =>
      h(
        NTag,
        { size: 'small', type: toppedIds.value.has(row.id) ? 'success' : 'default' },
        { default: () => (toppedIds.value.has(row.id) ? '已置顶' : '未置顶') },
      ),
  },
  {
    title: '更新时间',
    key: 'updated_at',
    width: 180,
    render: (row: SearchArticleItem) => formatDateTime(row.updated_at),
  },
  {
    title: '操作',
    key: 'actions',
    width: 280,
    render: (row: SearchArticleItem) =>
      h(NSpace, { size: 8 }, {
        default: () => [
          h(
            NButton,
            {
              size: 'small',
              tertiary: true,
              type: toppedIds.value.has(row.id) ? 'warning' : 'primary',
              loading: hotTopTogglingId.value === row.id,
              onClick: () => void toggleHotTop(row),
            },
            { default: () => (toppedIds.value.has(row.id) ? '取消置顶' : '热门置顶') },
          ),
          // 待可见的文章不能用这个按钮动：后端拒绝在 pending_review 上改可见性
          // （否则绕过合规判定）。放行只有"模型判 clean"或"判定失败转人工"两条路，
          // 所以这里给一个不可点的说明，而不是摆一个点了必然报错的「隐藏」。
          isPendingReview(row.visibility_status)
            ? h(
                NButton,
                {
                  size: 'small',
                  tertiary: true,
                  disabled: true,
                  title: '等模型合规判定；判 clean 自动公开，判存疑/失败自动转人工审核',
                },
                { default: () => '待合规判定' },
              )
            : h(
                NButton,
                {
                  size: 'small',
                  tertiary: true,
                  type: isAdminHidden(row.visibility_status) ? 'primary' : 'warning',
                  onClick: () => toggleVisibility(row),
                },
                { default: () => (isAdminHidden(row.visibility_status) ? '恢复' : '隐藏') },
              ),
          // 只对「已发布」的文章露出来：草稿 / 已拒文章本来就不该在公开面，
          // 退回草稿对它们是空操作，摆出来只会让运营以为自己没点中。
          row.publish_status === PUBLISH_PUBLISHED
            ? h(
                NButton,
                {
                  size: 'small',
                  tertiary: true,
                  onClick: () => openForceDemote(row),
                },
                { default: () => '退回草稿' },
              )
            : null,
          h(
            NButton,
            {
              size: 'small',
              tertiary: true,
              type: 'error',
              onClick: () => removeArticle(row),
            },
            { default: () => '删除' },
          ),
        ],
      }),
  },
]

let refreshSeq = 0

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await searchAdminArticles({ page: page.value, limit: limit.value, key: key.value.trim() || undefined })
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

/**
 * 置顶状态单独加载：失败不连坐文章列表（列表照常可搜、可隐藏、可删除）。
 * 拿不到时全部按「未置顶」渲染，真正的判定仍在后端。
 */
async function refreshHotTop() {
  try {
    const data = await getAdminHotTop()
    hotTopIdList.value = hotTopIds(data.list || [])
  } catch {
    hotTopIdList.value = []
  }
}

/** 行内一键切换；成功后只重取置顶状态，本行按钮与标签立即变，不重载整张列表。 */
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
      try {
        await setArticleAdminVisibility(row.id, next)
        message.success('操作已完成')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `操作失败：${error.message}` : '操作失败，请稍后重试')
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
      try {
        await deleteAdminArticles([row.id])
        // 文案与后端保持一致（handler 返回「删除成功」），不再由前端编造另一种说法。
        message.success('删除成功')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `删除失败：${error.message}` : '删除失败，请稍后重试')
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
  <NSpace vertical :size="20">
    <NCard class="admin-card">
      <div class="admin-toolbar">
        <NInput v-model:value="key" class="w-full md:max-w-[420px]" placeholder="搜索文章标题、摘要、作者" clearable @keyup.enter="search" @clear="search" />
        <NButton type="primary" :loading="loading" @click="search">搜索</NButton>
      </div>
    </NCard>

    <NCard class="admin-card" title="文章列表">
      <NDataTable
        :columns="columns"
        :data="rows"
        :loading="loading"
        :row-key="(row: SearchArticleItem) => row.id"
        :scroll-x="1200"
        :pagination="{ page, pageSize: limit, itemCount: total, onUpdatePage: (next: number) => (page = next) }"
        :bordered="false"
      />
    </NCard>

    <ForceDemoteModal
      v-if="demoteTarget"
      v-model:show="demoteVisible"
      :article-id="demoteTarget.id"
      :article-title="demoteTarget.title"
      @done="refresh"
    />
  </NSpace>
</template>


