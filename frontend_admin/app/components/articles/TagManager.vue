<script setup lang="ts">
/**
 * 标签管理（票 322）：全站词库唯一的人工写入口。
 *
 * 三条语义：
 *  1. 删除只对零引用标签开放，被引用时原样展示后端带篇数的可读文案且不刷新；
 *  2. 编辑是读—改—写，弹窗全量回填并全量提交；
 *  3. 标题重复时原样展示后端可读文案。
 */
import { computed, onMounted, ref, watch } from 'vue'
import {
  NButton,
  NCard,
  NInput,
  NModal,
  NSpace,
  NSwitch,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import { VueDraggable } from 'vue-draggable-plus'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import TagCard from '~/components/articles/TagCard.vue'
import { useSortPersist } from '~/composables/useSortPersist'
import { deleteAdminTags, getAdminTags, replaceAdminTagOrder, saveAdminTag } from '~/services/admin'
import type { TagListItem, TagWritePayload } from '~/types/api'
import { MOTION_EXPRESSIVE_MS } from '~/utils/motion'

type TagStatusFilter = 'all' | 'enabled' | 'disabled'

const STATUS_FILTER_OPTIONS: Array<{ label: string; value: TagStatusFilter }> = [
  { label: '全部', value: 'all' },
  { label: '启用', value: 'enabled' },
  { label: '停用', value: 'disabled' },
]

const message = useMessage()
const dialog = useDialog()

const loading = ref(false)
const saving = ref(false)
const togglingId = ref('')
const rows = ref<TagListItem[]>([])
const keyword = ref('')
const statusFilter = ref<TagStatusFilter>('all')

const filteredRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return rows.value.filter((row) => {
    if (statusFilter.value === 'enabled' && row.is_enabled === false) return false
    if (statusFilter.value === 'disabled' && row.is_enabled !== false) return false
    if (kw && !(row.title || '').toLowerCase().includes(kw)) return false
    return true
  })
})

/** 拖拽排序只在全量无过滤时允许，避免隐藏项被挤到末尾。 */
const dragEnabled = computed(() => keyword.value.trim() === '' && statusFilter.value === 'all')

let lastSavedOrder: string[] = []

function snapshotOrder() {
  lastSavedOrder = rows.value.map(row => row.id)
}

const sortPersist = useSortPersist({
  commit: async () => {
    await replaceAdminTagOrder(rows.value.map(row => row.id))
    snapshotOrder()
  },
  onError: () => {
    message.error('排序保存失败，正在恢复上一次成功的顺序')
  },
})

function onOrderChange() {
  if (!dragEnabled.value) return
  sortPersist.markDirty()
}

watch(() => sortPersist.state.value, (state) => {
  if (state !== 'error' || lastSavedOrder.length === 0) return
  const byId = new Map(rows.value.map(row => [row.id, row]))
  const restored = lastSavedOrder
    .map(id => byId.get(id))
    .filter((row): row is TagListItem => Boolean(row))
  if (restored.length === rows.value.length) rows.value = restored
})

/** 仅在过滤禁用拖拽，或排序处于待保存/保存中/错误时渲染轻状态胶囊。 */
const sortBanner = computed<{ text: string; type: 'default' | 'warning' | 'info' | 'error' } | null>(() => {
  if (!dragEnabled.value) {
    return {
      text: '过滤状态下不可拖动排序：先清空搜索或切回「全部」，避免把隐藏的标签挤到最后。',
      type: 'default',
    }
  }
  switch (sortPersist.state.value) {
    case 'pending':
      return { text: '顺序待保存（停止拖动 10 秒后自动保存）', type: 'warning' }
    case 'saving':
      return { text: '正在保存顺序…', type: 'info' }
    case 'error':
      return { text: '顺序保存失败，已恢复上一次成功的顺序', type: 'error' }
    default:
      return null
  }
})

const editorOpen = ref(false)
const editing = ref<TagListItem | null>(null)
const form = ref({ title: '', description: '', sort: 0, enabled: true })

async function refresh() {
  loading.value = true
  try {
    const data = await getAdminTags()
    rows.value = data.list || []
    snapshotOrder()
  } catch {
    message.error('标签列表加载失败')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = null
  form.value = { title: '', description: '', sort: 0, enabled: true }
  editorOpen.value = true
}

function openEdit(row: TagListItem) {
  editing.value = row
  form.value = {
    title: row.title || '',
    description: row.description || '',
    sort: row.sort ?? 0,
    enabled: row.is_enabled !== false,
  }
  editorOpen.value = true
}

function buildPayload(): TagWritePayload {
  const payload: TagWritePayload = {
    title: form.value.title.trim(),
    description: form.value.description,
    sort: form.value.sort,
    is_enabled: form.value.enabled,
  }
  if (editing.value?.id) payload.id = editing.value.id
  return payload
}

async function save() {
  if (!form.value.title.trim()) {
    message.warning('标签标题不能为空')
    return
  }
  saving.value = true
  try {
    await saveAdminTag(buildPayload())
    editorOpen.value = false
    message.success(editing.value ? '标签已更新' : '标签已新建')
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? error.message : '保存失败，请稍后重试')
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(row: TagListItem, enabled: boolean) {
  if (togglingId.value) return
  togglingId.value = row.id
  try {
    await saveAdminTag({
      id: row.id,
      title: row.title,
      sort: row.sort,
      description: row.description,
      is_enabled: enabled,
    })
    row.is_enabled = enabled
    message.success(enabled ? '标签已启用，发布页下拉里重新可选' : '标签已停用，发布页下拉里不再出现')
  } catch (error) {
    message.error(error instanceof Error ? error.message : '启停失败，请稍后重试')
  } finally {
    togglingId.value = ''
  }
}

function remove(row: TagListItem) {
  dialog.warning({
    title: '删除标签',
    content: `确认删除「${row.title}」？只有没被任何文章引用的标签才删得掉；文章还在用它的，请改用停用。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await deleteAdminTags([row.id])
        message.success('删除成功')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? error.message : '删除失败，请稍后重试')
      }
    },
  })
}

onMounted(refresh)
</script>

<template>
  <NCard class="admin-card">
    <div class="tag-toolbar">
      <div class="tag-toolbar__main">
        <NInput
          v-model:value="keyword"
          class="tag-toolbar__search"
          placeholder="按标题过滤标签"
          clearable
          data-role="tag-filter" />

        <div class="tag-chip-group" role="group" aria-label="标签状态筛选">
          <button
            v-for="item in STATUS_FILTER_OPTIONS"
            :key="item.value"
            type="button"
            class="tag-chip"
            :class="{ 'tag-chip--active': statusFilter === item.value }"
            :aria-pressed="statusFilter === item.value"
            :data-role="`tag-status-filter-${item.value}`"
            @click="statusFilter = item.value">
            {{ item.label }}
          </button>
        </div>

        <AdminInfoTip
          text="标签是全站词库：发布页只列出启用项。被文章引用的标签不可删除，请改用停用；拖动卡片可调排序，停止拖动 10 秒后自动保存（发布页与标签列表同序）。"
          label="标签管理与排序说明"
          :max-width="320" />
      </div>

      <div class="tag-toolbar__right">
        <span class="muted text-xs tabular-nums">
          共 {{ rows.length }} 个标签（含停用），当前显示 {{ filteredRows.length }} 个
        </span>
        <NButton type="primary" size="small" data-role="tag-create" @click="openCreate">新建标签</NButton>
      </div>
    </div>

    <div v-if="sortBanner" class="tag-sort-banner">
      <NTag size="small" :bordered="false" :type="sortBanner.type" data-role="tag-sort-hint">
        {{ sortBanner.text }}
      </NTag>
    </div>

    <VueDraggable
      v-if="dragEnabled"
      v-model="rows"
      class="tag-grid"
      :animation="MOTION_EXPRESSIVE_MS.dragSettle"
      handle=".tag-card__grip"
      ghost-class="tag-card--ghost"
      data-role="tag-grid"
      @end="onOrderChange">
      <TagCard
        v-for="row in filteredRows"
        :key="row.id"
        :row="row"
        draggable
        :toggling="togglingId === row.id"
        @edit="openEdit(row)"
        @toggle="void toggleEnabled(row, row.is_enabled === false)"
        @remove="remove(row)" />
    </VueDraggable>

    <div v-else class="tag-grid" data-role="tag-grid">
      <TagCard
        v-for="row in filteredRows"
        :key="row.id"
        :row="row"
        :toggling="togglingId === row.id"
        @edit="openEdit(row)"
        @toggle="void toggleEnabled(row, row.is_enabled === false)"
        @remove="remove(row)" />
    </div>

    <p v-if="!loading && filteredRows.length === 0" class="admin-empty" data-role="tag-empty">
      没有匹配的标签。
    </p>
  </NCard>

  <NModal
    v-model:show="editorOpen"
    preset="card"
    class="admin-modal"
    :title="editing ? '编辑标签' : '新建标签'"
    style="width: min(520px, calc(100vw - 2rem))">
    <NSpace vertical :size="12">
      <NInput v-model:value="form.title" placeholder="标签标题（必填）" data-role="tag-editor-title" />
      <NInput
        v-model:value="form.description"
        type="textarea"
        :rows="2"
        placeholder="描述（可选，仅后台可见）"
        data-role="tag-editor-description" />
      <div class="flex items-center gap-3">
        <NSwitch v-model:value="form.enabled" data-role="tag-editor-enabled" />
        <span class="muted text-sm">启用</span>
        <AdminInfoTip
          text="停用后不再出现在发布页的标签下拉中，已引用该标签的文章不受影响；排序在卡片列表里直接拖动调整。"
          label="标签启停与排序说明" />
      </div>
    </NSpace>

    <template #footer>
      <NSpace justify="end">
        <NButton data-role="tag-editor-cancel" @click="editorOpen = false">取消</NButton>
        <NButton type="primary" :loading="saving" data-role="tag-editor-save" @click="save">
          {{ editing ? '保存' : '创建' }}
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.tag-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.tag-toolbar__main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.tag-toolbar__search {
  width: min(100%, 240px);
}

.tag-toolbar__right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem;
}

.tag-chip-group {
  display: flex;
  align-items: center;
  gap: 0.375rem;
}

.tag-chip {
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
  .tag-chip:hover {
    border-color: var(--color-line-strong);
    color: var(--color-ink);
  }
}

.tag-chip:active {
  transform: scale(0.97);
}

.tag-chip--active {
  border-color: var(--color-ink);
  background: var(--color-ink);
  color: var(--color-on-strong);
}

.tag-sort-banner {
  margin-bottom: 0.75rem;
}
</style>
