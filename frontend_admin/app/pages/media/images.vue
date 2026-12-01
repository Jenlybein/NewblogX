<script setup lang="ts">
// 图片资源库（`/media/images`）：4–5 列视觉缩略图画廊 + 可选紧凑列表视图。
//
// 与「审核 → 图片审核」解耦（ADR-0034）：这里只展示成品库（status=pass），
// 去除 100% 重复的「已通过」状态列，补齐 Lightbox 大图预览、一键复制链接、
// 多选批量删除与标准 NPagination。
import { computed, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { IconCopy, IconExternalLink, IconLayoutGrid, IconList, IconTrash } from '@tabler/icons-vue'
import {
  NButton,
  NCard,
  NCheckbox,
  NDataTable,
  NDatePicker,
  NEmpty,
  NInput,
  NModal,
  NPagination,
  NSpace,
  NSpin,
  useDialog,
  useMessage,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { deleteImages, getImages } from '~/services/admin'
import type { ImageListItem } from '~/types/api'
import { formatDateTime } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loadingImages = ref(true)
const deleting = ref(false)
const IMAGE_PAGE_SIZE = 20
const imagePage = ref(1)
const imageTotal = ref(0)
const images = ref<ImageListItem[]>([])
const keyword = ref('')
const dateRange = ref<[number, number] | null>(null)
const viewMode = ref<'grid' | 'list'>('grid')
const selectedIds = ref<string[]>([])
const lightboxTarget = ref<ImageListItem | null>(null)

const selectedSet = computed(() => new Set(selectedIds.value))
const selectableIds = computed(() => images.value.map(row => String(row.id || '')).filter(Boolean))
const allSelected = computed(
  () => selectableIds.value.length > 0 && selectableIds.value.every(id => selectedSet.value.has(id)),
)

function toDay(ms: number): string {
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

function formatFileSize(bytes?: number | null): string {
  const value = Number(bytes) || 0
  if (value >= 1024 * 1024) return `${(value / (1024 * 1024)).toFixed(2)} MB`
  return `${Math.max(1, Math.round(value / 1024))} KB`
}

async function copyImageUrl(url?: string | null) {
  const target = String(url || '').trim()
  if (!target) {
    message.warning('该图片暂无可用链接')
    return
  }
  try {
    await navigator.clipboard.writeText(target)
    message.success('图片链接已复制')
  } catch {
    message.error('复制失败，请手动复制')
  }
}

function toggleSelect(id: string) {
  if (!id) return
  if (selectedSet.value.has(id)) {
    selectedIds.value = selectedIds.value.filter(item => item !== id)
  } else {
    selectedIds.value = [...selectedIds.value, id]
  }
}

function toggleSelectAll() {
  if (allSelected.value) {
    selectedIds.value = []
    return
  }
  selectedIds.value = [...selectableIds.value]
}

function onTableChecked(keys: Array<string | number>) {
  selectedIds.value = keys.map(String)
}

const listColumns = [
  { type: 'selection' as const, width: 40 },
  {
    title: '预览',
    key: 'url',
    width: 84,
    render: (row: ImageListItem) => {
      const src = String(row.url || '')
      return h(
        'button',
        {
          type: 'button',
          class: 'image-list-thumb',
          title: '点击查看大图',
          onClick: () => {
            lightboxTarget.value = row
          },
        },
        src ? [h('img', { src, alt: String(row.file_name || row.id || '') })] : [],
      )
    },
  },
  {
    title: '文件',
    key: 'file_name',
    minWidth: 320,
    render: (row: ImageListItem) =>
      h('div', { class: 'image-list-file' }, [
        h('strong', { class: 'image-list-file__name', title: String(row.file_name || '-') }, String(row.file_name || '-')),
        h('span', { class: 'image-list-file__meta tabular-nums', title: String(row.object_key || '') }, `${formatFileSize(row.size)} · ${row.object_key || '-'}`),
      ]),
  },
  {
    title: '创建时间',
    key: 'created_at',
    width: 152,
    render: (row: ImageListItem) => h('span', { class: 'muted text-xs tabular-nums' }, formatDateTime(String(row.created_at || ''))),
  },
  {
    title: '操作',
    key: 'actions',
    width: 156,
    render: (row: ImageListItem) =>
      h(NSpace, { size: 6, wrap: false }, {
        default: () => [
          h(
            NButton,
            {
              size: 'tiny',
              tertiary: true,
              onClick: () => void copyImageUrl(row.url),
            },
            { default: () => '复制链接' },
          ),
          h(
            NButton,
            {
              size: 'tiny',
              tertiary: true,
              type: 'error',
              disabled: !row.id || deleting.value,
              onClick: () => removeImage(row),
            },
            { default: () => '删除' },
          ),
        ],
      }),
  },
]

let refreshSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null

async function refreshImages() {
  const seq = ++refreshSeq
  loadingImages.value = true
  try {
    const data = await getImages({
      page: imagePage.value,
      limit: IMAGE_PAGE_SIZE,
      status: 'pass',
      key: keyword.value.trim() || undefined,
      start_at: dateRange.value ? toDay(dateRange.value[0]) : undefined,
      end_at: dateRange.value ? toDay(dateRange.value[1]) : undefined,
    })
    if (seq !== refreshSeq) return
    images.value = data.list || []
    imageTotal.value = data.count ?? 0
    selectedIds.value = []
  } catch (error) {
    if (seq === refreshSeq) message.error(`图片资源加载失败：${(error as Error).message}`)
  } finally {
    if (seq === refreshSeq) loadingImages.value = false
  }
}

function removeImage(row: ImageListItem) {
  if (!row.id) return
  dialog.warning({
    title: '删除图片',
    content: `将从存储与图片库中删除「${row.file_name || row.object_key || row.id}」。若它被文章当封面或正文引用，文章里会显示为破图。确定吗？`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      deleting.value = true
      try {
        await deleteImages([String(row.id)])
        message.success('图片已删除')
        if (lightboxTarget.value?.id === row.id) lightboxTarget.value = null
      } catch (error) {
        message.error(`删除失败：${(error as Error).message}`)
      } finally {
        deleting.value = false
      }
      await refreshImages()
    },
  })
}

function removeSelected() {
  const ids = selectedIds.value.slice()
  if (ids.length === 0) return
  dialog.warning({
    title: '批量删除图片',
    content: `将从存储与图片库中删除选中的 ${ids.length} 张图片。若其中有图片被文章引用，对应位置会显示为破图。确定继续？`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      deleting.value = true
      try {
        await deleteImages(ids)
        message.success(`已删除 ${ids.length} 张图片`)
        if (lightboxTarget.value?.id && ids.includes(String(lightboxTarget.value.id))) {
          lightboxTarget.value = null
        }
      } catch (error) {
        message.error(`批量删除失败：${(error as Error).message}`)
      } finally {
        deleting.value = false
      }
      await refreshImages()
    },
  })
}

function applyFilter() {
  if (imagePage.value !== 1) {
    imagePage.value = 1
    return
  }
  void refreshImages()
}

watch(dateRange, applyFilter)
watch(keyword, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    applyFilter()
  }, 300)
})
watch(imagePage, refreshImages)
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
onMounted(() => {
  void refreshImages()
})
</script>

<template>
  <NCard class="admin-card">
    <div class="images-toolbar">
      <div class="images-toolbar__filters">
        <NInput
          v-model:value="keyword"
          placeholder="搜文件名或标识"
          clearable
          class="images-toolbar__search"
          data-role="image-search" />
        <NDatePicker
          v-model:value="dateRange"
          type="daterange"
          clearable
          class="images-toolbar__date"
          data-role="image-date-range" />
        <AdminInfoTip
          text="资源库仅展示审核通过的成品图片；待审核或已驳回的图片请在「审核 → 图片审核」中处理。"
          label="图片资源库说明" />
      </div>

      <div class="images-toolbar__actions">
        <span class="images-toolbar__count tabular-nums">共 {{ imageTotal }} 张</span>

        <NButton
          v-if="viewMode === 'grid' && images.length > 0"
          size="small"
          quaternary
          @click="toggleSelectAll">
          {{ allSelected ? '取消全选' : '全选本页' }}
        </NButton>

        <NButton
          size="small"
          :type="selectedIds.length > 0 ? 'error' : 'default'"
          :disabled="selectedIds.length === 0"
          :loading="deleting"
          data-role="image-batch-delete"
          @click="removeSelected">
          批量删除（{{ selectedIds.length }}）
        </NButton>

        <div class="images-view-switch" role="group" aria-label="切换视图">
          <button
            type="button"
            class="images-view-btn"
            :class="{ 'images-view-btn--active': viewMode === 'grid' }"
            :aria-pressed="viewMode === 'grid'"
            aria-label="画廊视图"
            title="画廊视图"
            data-role="image-view-grid"
            @click="viewMode = 'grid'">
            <IconLayoutGrid :size="15" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="images-view-btn"
            :class="{ 'images-view-btn--active': viewMode === 'list' }"
            :aria-pressed="viewMode === 'list'"
            aria-label="列表视图"
            title="列表视图"
            data-role="image-view-list"
            @click="viewMode = 'list'">
            <IconList :size="15" aria-hidden="true" />
          </button>
        </div>
      </div>
    </div>

    <div v-if="loadingImages && images.length === 0" class="images-loading">
      <NSpin size="small" />
    </div>

    <NEmpty v-else-if="!loadingImages && images.length === 0" description="没有符合条件的图片资源" />

    <div v-else-if="viewMode === 'grid'" class="image-gallery">
      <article
        v-for="row in images"
        :key="String(row.id || row.object_key)"
        class="image-asset-card"
        :class="{ 'image-asset-card--selected': selectedSet.has(String(row.id || '')) }"
        data-role="image-asset-card"
        :data-id="row.id">
        <div class="image-asset-card__stage">
          <button
            type="button"
            class="image-asset-card__preview-btn"
            :aria-label="`预览图片：${row.file_name || row.id}`"
            :data-role="`image-preview-${row.id}`"
            @click="lightboxTarget = row">
            <img v-if="row.url" :src="String(row.url)" :alt="String(row.file_name || row.id || '')">
          </button>

          <div
            class="image-asset-card__check"
            :data-role="`image-select-${row.id}`"
            @click.stop="toggleSelect(String(row.id || ''))">
            <NCheckbox :checked="selectedSet.has(String(row.id || ''))" />
          </div>

          <span class="image-asset-card__size tabular-nums">{{ formatFileSize(row.size) }}</span>
        </div>

        <div class="image-asset-card__body">
          <strong class="image-asset-card__name" :title="String(row.file_name || row.object_key || '-')">
            {{ row.file_name || row.object_key || '-' }}
          </strong>
          <div class="image-asset-card__foot">
            <span class="image-asset-card__time tabular-nums">{{ formatDateTime(String(row.created_at || '')) }}</span>
            <div class="image-asset-card__actions">
              <NButton
                size="tiny"
                quaternary
                circle
                :data-role="`image-copy-${row.id}`"
                aria-label="复制链接"
                title="复制链接"
                @click="void copyImageUrl(row.url)">
                <template #icon><IconCopy :size="14" aria-hidden="true" /></template>
              </NButton>
              <NButton
                size="tiny"
                quaternary
                circle
                type="error"
                :disabled="!row.id || deleting"
                :data-role="`image-delete-${row.id}`"
                aria-label="删除图片"
                title="删除"
                @click="removeImage(row)">
                <template #icon><IconTrash :size="14" aria-hidden="true" /></template>
              </NButton>
            </div>
          </div>
        </div>
      </article>
    </div>

    <NDataTable
      v-else
      :columns="listColumns"
      :data="images"
      :loading="loadingImages"
      :row-key="(row: ImageListItem) => String(row.id || row.object_key || '')"
      :checked-row-keys="selectedIds"
      :scroll-x="860"
      :bordered="false"
      @update:checked-row-keys="onTableChecked" />

    <div v-if="imageTotal > IMAGE_PAGE_SIZE || imagePage > 1" class="images-pager">
      <NPagination
        :page="imagePage"
        :page-size="IMAGE_PAGE_SIZE"
        :item-count="imageTotal"
        @update:page="(next: number) => (imagePage = next)" />
    </div>

    <!-- Lightbox 大图预览 -->
    <NModal
      :show="Boolean(lightboxTarget)"
      preset="card"
      :title="lightboxTarget?.file_name || '图片预览'"
      style="width: min(820px, calc(100vw - 2rem))"
      @update:show="(show: boolean) => { if (!show) lightboxTarget = null }">
      <div v-if="lightboxTarget" class="image-lightbox">
        <div class="image-lightbox__stage">
          <img
            v-if="lightboxTarget.url"
            :src="String(lightboxTarget.url)"
            :alt="String(lightboxTarget.file_name || '')"
            data-role="image-lightbox-img">
        </div>

        <div class="image-lightbox__meta">
          <span class="tabular-nums">{{ formatFileSize(lightboxTarget.size) }}</span>
          <span class="image-lightbox__key" :title="String(lightboxTarget.object_key || '')">{{ lightboxTarget.object_key || '-' }}</span>
          <span class="tabular-nums">{{ formatDateTime(String(lightboxTarget.created_at || '')) }}</span>
        </div>

        <div class="image-lightbox__actions">
          <NSpace :size="8">
            <NButton size="small" type="primary" @click="void copyImageUrl(lightboxTarget.url)">
              <template #icon><IconCopy :size="14" aria-hidden="true" /></template>
              复制链接
            </NButton>
            <NButton
              v-if="lightboxTarget.url"
              size="small"
              tag="a"
              :href="String(lightboxTarget.url)"
              target="_blank"
              rel="noopener noreferrer">
              <template #icon><IconExternalLink :size="14" aria-hidden="true" /></template>
              新标签打开
            </NButton>
          </NSpace>
          <NButton
            size="small"
            type="error"
            tertiary
            :disabled="!lightboxTarget.id || deleting"
            @click="removeImage(lightboxTarget)">
            删除图片
          </NButton>
        </div>
      </div>
    </NModal>
  </NCard>
</template>

<style scoped>
.images-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.images-toolbar__filters {
  display: flex;
  flex: 1 1 320px;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}

.images-toolbar__search {
  flex: 1 1 180px;
  min-width: 0;
  max-width: 240px;
}

.images-toolbar__date {
  flex: 1 1 220px;
  min-width: 0;
  max-width: 268px;
}

.images-toolbar__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.images-toolbar__count {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.images-view-switch {
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.images-view-btn {
  display: inline-flex;
  width: 1.75rem;
  height: 1.5rem;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-ink-muted);
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.images-view-btn--active {
  background: var(--color-surface);
  color: var(--color-ink);
  box-shadow: var(--shadow-sm);
}

.images-loading {
  display: flex;
  justify-content: center;
  padding: 2.5rem 0;
}

.image-gallery {
  display: grid;
  gap: 0.75rem;
  grid-template-columns: repeat(auto-fill, minmax(188px, 1fr));
}

.image-asset-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  transition: border-color var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .image-asset-card:hover {
    border-color: var(--color-line-strong);
  }
}

.image-asset-card--selected {
  border-color: var(--color-ink);
}

.image-asset-card__stage {
  position: relative;
  aspect-ratio: 4 / 3;
  overflow: hidden;
  background: var(--color-bg-subtle);
  border-bottom: 1px solid var(--color-line-faint);
}

.image-asset-card__preview-btn {
  display: block;
  width: 100%;
  height: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: zoom-in;
}

.image-asset-card__preview-btn img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.image-asset-card__check {
  position: absolute;
  top: 0.375rem;
  left: 0.375rem;
  display: inline-flex;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background: color-mix(in srgb, var(--color-surface) 88%, transparent);
  cursor: pointer;
}

.image-asset-card__size {
  position: absolute;
  right: 0.375rem;
  bottom: 0.375rem;
  padding: 0.0625rem 0.4375rem;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--color-surface-inverse) 78%, transparent);
  color: var(--color-on-inverse);
  font-family: var(--font-mono);
  font-size: 0.625rem;
  line-height: 1.5;
}

.image-asset-card__body {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  padding: 0.5rem 0.625rem;
}

.image-asset-card__name {
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.75rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.image-asset-card__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.25rem;
}

.image-asset-card__time {
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.6875rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.image-asset-card__actions {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 0.125rem;
}

:deep(.image-list-thumb) {
  display: block;
  width: 64px;
  height: 40px;
  padding: 0;
  overflow: hidden;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
  cursor: zoom-in;
}

:deep(.image-list-thumb img) {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

:deep(.image-list-file) {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  min-width: 0;
}

:deep(.image-list-file__name) {
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.image-list-file__meta) {
  overflow: hidden;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.images-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1rem;
}

.image-lightbox {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.image-lightbox__stage {
  display: flex;
  align-items: center;
  justify-content: center;
  max-height: 62vh;
  overflow: hidden;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.image-lightbox__stage img {
  display: block;
  max-width: 100%;
  max-height: 62vh;
  object-fit: contain;
}

.image-lightbox__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.image-lightbox__key {
  flex: 1 1 200px;
  min-width: 0;
  overflow: hidden;
  font-family: var(--font-mono);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.image-lightbox__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

@media (max-width: 640px) {
  .images-toolbar__search,
  .images-toolbar__date {
    flex: 1 1 100%;
    max-width: 100%;
  }
}
</style>
