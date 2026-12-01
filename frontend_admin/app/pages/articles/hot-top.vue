<script setup lang="ts">
/**
 * 热门置顶（首页运营位）。
 *
 * 唯一真相是 `article_hot_top_models`（ADR-0015 决策 5）：
 *   - 紧凑可拖拽排序槽位（支持拖拽与 ↑/↓ 键盘/按钮微调），与标签/合集保持一致；
 *   - `PATCH /articles/hot-top/order` 是全量替换（含失效项），重排后静默同步服务端顺序，不闪全表 loading。
 */
import { computed, onMounted, ref } from 'vue'
import { IconArrowDown, IconArrowUp, IconGripVertical, IconTrash } from '@tabler/icons-vue'
import { NButton, NCard, NEmpty, NSpace, NSpin, NTag, useDialog, useMessage } from 'naive-ui'
import { VueDraggable } from 'vue-draggable-plus'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { getAdminHotTop, removeArticleHotTop, updateHotTopOrder } from '~/services/admin'
import type { HotTopAdminItem } from '~/types/api'
import { resolveArticleCoverSrc } from '~/utils/articleCover'
import { HOT_TOP_LIMIT, canMoveHotTop, hotTopIds, moveHotTop, staleHotTopIds } from '~/utils/hotTop'
import { MOTION_EXPRESSIVE_MS } from '~/utils/motion'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const ordering = ref(false)
const cleaning = ref(false)
const rows = ref<HotTopAdminItem[]>([])
const failedCoverSrcs = ref<Set<string>>(new Set())

let lastCommittedIds: string[] = []

const staleIds = computed(() => staleHotTopIds(rows.value))

function markCoverFailed(src: string) {
  if (!src) return
  const next = new Set(failedCoverSrcs.value)
  next.add(src)
  failedCoverSrcs.value = next
}

function coverOf(row: HotTopAdminItem): string {
  return resolveArticleCoverSrc(row, failedCoverSrcs.value)
}

async function silentSync() {
  const data = await getAdminHotTop()
  rows.value = data.list || []
  lastCommittedIds = hotTopIds(rows.value)
}

async function refresh() {
  loading.value = true
  try {
    await silentSync()
  } catch {
    message.error('热门置顶列表加载失败')
  } finally {
    loading.value = false
  }
}

async function commitOrder(nextIds: string[]) {
  if (ordering.value) return
  if (nextIds.join('|') === lastCommittedIds.join('|')) return

  ordering.value = true
  try {
    await updateHotTopOrder(nextIds)
    await silentSync()
    message.success('顺序已保存')
  } catch (error) {
    message.error(error instanceof Error ? `顺序保存失败：${error.message}` : '顺序保存失败，请稍后重试')
    try {
      await silentSync()
    } catch {
      // 忽略二次同步错误，保留已有错误提示。
    }
  } finally {
    ordering.value = false
  }
}

async function moveRow(index: number, direction: 'up' | 'down') {
  if (ordering.value) return
  const next = moveHotTop(rows.value, index, direction)
  const nextIds = hotTopIds(next)
  if (nextIds.join('|') === hotTopIds(rows.value).join('|')) return
  rows.value = next
  await commitOrder(nextIds)
}

function onDragEnd() {
  void commitOrder(hotTopIds(rows.value))
}

function removeRow(row: HotTopAdminItem) {
  dialog.warning({
    title: '移除热门置顶',
    content: `确认把「${row.title || '这篇文章'}」从热门置顶移除？首页会立即少一个位子。`,
    positiveText: '移除',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await removeArticleHotTop(row.article_id)
        message.success('已移除')
        await silentSync()
      } catch (error) {
        message.error(error instanceof Error ? `移除失败：${error.message}` : '移除失败，请稍后重试')
        await refresh()
      }
    },
  })
}

function cleanupStale() {
  const ids = staleIds.value.slice()
  if (ids.length === 0) return

  dialog.warning({
    title: '清理失效置顶',
    content: `将移除 ${ids.length} 条已失效的置顶（文章已隐藏、退回草稿或删除）。展示中的置顶不受影响。`,
    positiveText: '清理',
    negativeText: '取消',
    async onPositiveClick() {
      cleaning.value = true
      try {
        const results = await Promise.allSettled(ids.map(id => removeArticleHotTop(id)))
        const failed = results.filter(result => result.status === 'rejected').length
        if (failed > 0) {
          message.warning(`已清理 ${ids.length - failed} 条，${failed} 条失败，可再点一次重试`)
        } else {
          message.success(`已清理 ${ids.length} 条失效置顶`)
        }
      } finally {
        cleaning.value = false
        await silentSync().catch(() => refresh())
      }
    },
  })
}

onMounted(refresh)
</script>

<template>
  <NCard class="admin-card">
    <div class="hot-top-head">
      <div class="hot-top-head__left">
        <span class="hot-top-pill tabular-nums">已置顶 {{ rows.length }} / {{ HOT_TOP_LIMIT }}</span>
        <span v-if="ordering" class="hot-top-saving">正在保存顺序…</span>
        <AdminInfoTip
          :text="`首页运营位按从上到下的顺序展示，最多 ${HOT_TOP_LIMIT} 条。文章被隐藏、退回草稿或删除后置顶行会保留并标为「已失效」（首页不展示），可一键清理。`"
          label="热门置顶规则说明" />
      </div>

      <NSpace :size="8" align="center">
        <NButton size="small" quaternary :loading="loading" @click="refresh">刷新</NButton>
        <NButton
          size="small"
          type="error"
          :loading="cleaning"
          :disabled="staleIds.length === 0"
          @click="cleanupStale">
          清理失效（{{ staleIds.length }}）
        </NButton>
      </NSpace>
    </div>

    <div v-if="loading && rows.length === 0" class="hot-top-loading" data-role="hot-top-loading">
      <NSpin size="small" />
    </div>

    <NEmpty v-else-if="!loading && rows.length === 0" description="暂无热门置顶文章，可在「文章列表」中将文章加入热门置顶" />

    <VueDraggable
      v-else
      v-model="rows"
      class="hot-top-list"
      :animation="MOTION_EXPRESSIVE_MS.dragSettle"
      handle=".hot-top-slot__grip"
      ghost-class="hot-top-slot--ghost"
      :disabled="ordering"
      @end="onDragEnd">
      <article
        v-for="(row, index) in rows"
        :key="row.article_id"
        class="hot-top-slot"
        :class="{ 'hot-top-slot--stale': row.stale }"
        data-role="hot-top-slot"
        :data-id="row.article_id">
        <span class="hot-top-slot__grip" title="拖动调整顺序" aria-hidden="true">
          <IconGripVertical :size="16" />
        </span>

        <span class="hot-top-slot__rank tabular-nums">#{{ index + 1 }}</span>

        <div class="hot-top-slot__cover">
          <img
            v-if="coverOf(row)"
            :src="coverOf(row)"
            :alt="row.title || '置顶封面'"
            @error="markCoverFailed(coverOf(row))">
          <div v-else class="hot-top-slot__cover-fallback" aria-hidden="true" />
        </div>

        <div class="hot-top-slot__body">
          <strong class="hot-top-slot__title" :title="row.title || '（无标题）'">
            {{ row.title || '（无标题）' }}
          </strong>
          <NTag
            size="small"
            :bordered="false"
            :type="row.stale ? 'warning' : 'success'">
            {{ row.stale ? '已失效' : '展示中' }}
          </NTag>
        </div>

        <div class="hot-top-slot__actions">
          <NButton
            size="tiny"
            quaternary
            circle
            :disabled="ordering || !canMoveHotTop(index, rows.length, 'up')"
            :data-role="`hot-top-up-${row.article_id}`"
            aria-label="上移"
            title="上移"
            @click="void moveRow(index, 'up')">
            <template #icon><IconArrowUp :size="15" aria-hidden="true" /></template>
          </NButton>
          <NButton
            size="tiny"
            quaternary
            circle
            :disabled="ordering || !canMoveHotTop(index, rows.length, 'down')"
            :data-role="`hot-top-down-${row.article_id}`"
            aria-label="下移"
            title="下移"
            @click="void moveRow(index, 'down')">
            <template #icon><IconArrowDown :size="15" aria-hidden="true" /></template>
          </NButton>
          <NButton
            size="tiny"
            quaternary
            circle
            type="error"
            :disabled="ordering"
            :data-role="`hot-top-remove-${row.article_id}`"
            aria-label="移除"
            title="移除"
            @click="removeRow(row)">
            <template #icon><IconTrash :size="15" aria-hidden="true" /></template>
          </NButton>
        </div>
      </article>
    </VueDraggable>
  </NCard>
</template>

<style scoped>
.hot-top-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.hot-top-head__left {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.hot-top-pill {
  padding: 0.1875rem 0.625rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  background: var(--color-bg-subtle);
  color: var(--color-ink);
  font-size: 0.75rem;
  font-weight: 600;
}

.hot-top-saving {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.hot-top-loading {
  display: flex;
  justify-content: center;
  padding: 2.5rem 0;
}

.hot-top-list {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.hot-top-slot {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  transition:
    border-color var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .hot-top-slot:hover {
    border-color: var(--color-line-strong);
    background: var(--color-surface-raised);
  }
}

.hot-top-slot--stale {
  background: var(--color-bg-subtle);
}

.hot-top-slot--ghost {
  border-style: dashed;
  border-color: var(--color-line-strong);
  background: transparent;
  opacity: 0.55;
}

.hot-top-slot__grip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--color-ink-faint);
  cursor: grab;
  user-select: none;
}

.hot-top-slot__grip:active {
  cursor: grabbing;
}

.hot-top-slot__rank {
  min-width: 2rem;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  font-weight: 600;
}

.hot-top-slot__cover {
  width: 72px;
  height: 40px;
  flex: 0 0 72px;
  overflow: hidden;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
}

.hot-top-slot__cover img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.hot-top-slot__cover-fallback {
  display: block;
  width: 100%;
  height: 100%;
  background: transparent;
}

.hot-top-slot__body {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  align-items: center;
  gap: 0.5rem;
}

.hot-top-slot__title {
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hot-top-slot__actions {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 0.25rem;
}
</style>
