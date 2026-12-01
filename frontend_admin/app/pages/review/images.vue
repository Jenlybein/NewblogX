<script setup lang="ts">
/**
 * 图片审核（`/review/images`，ADR-0034）：视觉卡片画廊 + Lightbox 预览。
 *
 * 放行 = 通过并在存储侧解禁；驳回 = 判定违规并删除存储对象（不可逆）。
 * 每张卡片独立维护忙碌态（busyIds），处置某一张时不锁死其余卡片。
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  NButton,
  NCard,
  NCheckbox,
  NEmpty,
  NInput,
  NModal,
  NPagination,
  NSpace,
  NSpin,
  NTab,
  NTabs,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { auditImage, deleteImages, getImages } from '~/services/admin'
import type { ImageListItem } from '~/types/api'
import { formatDateTime, shortId } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const batchBusy = ref(false)
const busyIds = ref<Record<string, boolean>>({})
const PAGE_SIZE = 16
const page = ref(1)
const total = ref(0)
const images = ref<ImageListItem[]>([])
const keyword = ref('')
const queue = ref<'open' | 'blocked'>('open')
const selectedIds = ref<string[]>([])
const previewItem = ref<ImageListItem | null>(null)

const previewVisible = computed({
  get: () => previewItem.value !== null,
  set: (value: boolean) => {
    if (!value) previewItem.value = null
  },
})

const selectableIds = computed(() => images.value.map(item => String(item.id || '')).filter(Boolean))
const allSelected = computed(
  () => selectableIds.value.length > 0 && selectableIds.value.every(id => selectedIds.value.includes(id)),
)

function statusTagType(status: string) {
  if (status === 'review' || status === 'block') return 'error' as const
  return 'warning' as const
}

function isBusy(id?: string): boolean {
  if (!id) return false
  return Boolean(busyIds.value[id])
}

function setBusy(id: string, busy: boolean) {
  if (busy) {
    busyIds.value = { ...busyIds.value, [id]: true }
    return
  }
  const { [id]: _, ...rest } = busyIds.value
  busyIds.value = rest
}

function toggleSelect(id: string, checked: boolean) {
  if (!id) return
  if (checked) {
    if (!selectedIds.value.includes(id)) {
      selectedIds.value = [...selectedIds.value, id]
    }
    return
  }
  selectedIds.value = selectedIds.value.filter(item => item !== id)
}

function toggleSelectAll(checked: boolean) {
  selectedIds.value = checked ? [...selectableIds.value] : []
}

function openPreview(item: ImageListItem) {
  previewItem.value = item
}

let refreshSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await getImages({
      page: page.value,
      limit: PAGE_SIZE,
      status: queue.value === 'open' ? 'pending,review' : 'block',
      key: keyword.value.trim() || undefined,
    })
    if (seq !== refreshSeq) return
    images.value = data.list || []
    total.value = data.count ?? 0
    selectedIds.value = []
    if (previewItem.value) {
      const stillExists = images.value.find(item => String(item.id) === String(previewItem.value?.id))
      previewItem.value = stillExists ?? null
    }
  } catch (error) {
    if (seq === refreshSeq) message.error(`待审图片加载失败：${(error as Error).message}`)
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

/** 放行或驳回单张；驳回走二次确认（不可逆）。 */
function handleAudit(row: ImageListItem, action: 'approve' | 'reject') {
  const id = String(row.id || '')
  if (!id || isBusy(id) || batchBusy.value) return
  const run = async () => {
    setBusy(id, true)
    try {
      await auditImage(id, action)
      message.success(action === 'approve' ? '已放行' : '已驳回')
      if (String(previewItem.value?.id || '') === id) {
        previewItem.value = null
      }
    } catch (error) {
      message.error(`${action === 'approve' ? '放行' : '驳回'}失败：${(error as Error).message}`)
    } finally {
      setBusy(id, false)
    }
    await refresh()
  }
  if (action === 'approve') {
    void run()
    return
  }
  dialog.warning({
    title: '驳回图片',
    content: `驳回后「${row.file_name || row.id}」会被判定违规并删除存储里的文件，无法恢复。确定吗？`,
    positiveText: '驳回',
    negativeText: '取消',
    onPositiveClick: run,
  })
}

function removeImage(row: ImageListItem) {
  const id = String(row.id || '')
  if (!id || isBusy(id) || batchBusy.value) return
  dialog.warning({
    title: '删除图片',
    content: `将从存储与图片库中删除「${row.file_name || row.object_key || row.id}」。确定吗？`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      setBusy(id, true)
      try {
        await deleteImages([id])
        message.success('图片已删除')
        if (String(previewItem.value?.id || '') === id) {
          previewItem.value = null
        }
      } catch (error) {
        message.error(`删除失败：${(error as Error).message}`)
      } finally {
        setBusy(id, false)
      }
      await refresh()
    },
  })
}

function handleBatchAudit(action: 'approve' | 'reject') {
  if (selectedIds.value.length === 0 || batchBusy.value) return
  const ids = [...selectedIds.value]
  const label = action === 'approve' ? '放行' : '驳回'
  dialog.warning({
    title: `确认批量${label}`,
    content:
      action === 'approve'
        ? `确认放行已选的 ${ids.length} 张图片？放行后将对读者可见。`
        : `确认驳回已选的 ${ids.length} 张图片？驳回后会判定违规并删除存储文件，无法恢复。`,
    positiveText: `批量${label}`,
    negativeText: '取消',
    async onPositiveClick() {
      batchBusy.value = true
      try {
        const results = await Promise.allSettled(ids.map(id => auditImage(id, action)))
        const failed = results.filter(r => r.status === 'rejected').length
        const succeeded = results.length - failed
        if (failed === 0) {
          message.success(`已${label} ${succeeded} 张图片`)
        } else {
          message.warning(`成功 ${succeeded} 张，失败 ${failed} 张`)
        }
      } finally {
        batchBusy.value = false
      }
      await refresh()
    },
  })
}

function handleBatchDelete() {
  if (selectedIds.value.length === 0 || batchBusy.value) return
  const ids = [...selectedIds.value]
  dialog.warning({
    title: '确认批量删除',
    content: `将从存储与图片库中永久删除已选的 ${ids.length} 张图片，无法恢复。确定吗？`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      batchBusy.value = true
      try {
        await deleteImages(ids)
        message.success(`已删除 ${ids.length} 张图片`)
      } catch (error) {
        message.error(`批量删除失败：${(error as Error).message}`)
      } finally {
        batchBusy.value = false
      }
      await refresh()
    },
  })
}

function applyFilter() {
  selectedIds.value = []
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
}

watch(queue, applyFilter)
watch(keyword, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    applyFilter()
  }, 300)
})
watch(page, () => {
  selectedIds.value = []
  void refresh()
})
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
onMounted(() => {
  void refresh()
})
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="img-audit__head">
        <div class="img-audit__title-line">
          <span class="img-audit__title">图片审核</span>
          <AdminInfoTip
            label="图片审核规则说明"
            text="待处理包含未出结论与疑似需人工复核的图片；放行后立即对读者可见，驳回将判定违规并删除存储文件（不可逆）。"
          />
          <NTag size="small" :bordered="false" class="tabular-nums">
            {{ queue === 'open' ? '待处理' : '已驳回' }} {{ total }} 张
          </NTag>
        </div>
        <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
      </div>
    </template>

    <!-- 工具条：队列分段切换 + 搜索 + 全选本页 -->
    <div class="img-audit__toolbar">
      <div class="img-audit__tabs-wrap">
        <NTabs v-model:value="queue" type="segment" size="small" data-role="image-audit-queue">
          <NTab name="open">待处理</NTab>
          <NTab name="blocked">已驳回</NTab>
        </NTabs>
      </div>

      <div class="img-audit__filters">
        <NInput
          v-model:value="keyword"
          size="small"
          placeholder="搜文件名或标识"
          clearable
          class="img-audit__search"
          data-role="image-audit-search"
        />
        <label v-if="images.length > 0" class="img-audit__select-all">
          <NCheckbox :checked="allSelected" @update:checked="toggleSelectAll" />
          <span>全选本页</span>
        </label>
      </div>
    </div>

    <!-- 上下文批量处置条：仅勾选时出现 -->
    <div v-if="selectedIds.length > 0" class="img-audit__batch-bar" data-role="image-batch-bar">
      <span class="img-audit__batch-count tabular-nums">已选 {{ selectedIds.length }} 张</span>
      <NSpace :size="8">
        <template v-if="queue === 'open'">
          <NButton size="small" type="primary" :loading="batchBusy" @click="handleBatchAudit('approve')">
            批量放行（{{ selectedIds.length }}）
          </NButton>
          <NButton size="small" type="warning" secondary :loading="batchBusy" @click="handleBatchAudit('reject')">
            批量驳回（{{ selectedIds.length }}）
          </NButton>
        </template>
        <NButton size="small" type="error" secondary :loading="batchBusy" @click="handleBatchDelete">
          批量删除（{{ selectedIds.length }}）
        </NButton>
        <NButton size="small" quaternary :disabled="batchBusy" @click="selectedIds = []">取消选择</NButton>
      </NSpace>
    </div>

    <!-- 3~4 列视觉审核卡片网格 -->
    <NSpin :show="loading">
      <NEmpty
        v-if="!loading && images.length === 0"
        class="py-12"
        :description="queue === 'open' ? '待审队列为空' : '暂无已驳回图片'"
      />

      <div v-else class="img-audit__grid">
        <article
          v-for="item in images"
          :key="String(item.id || item.object_key)"
          class="img-audit__card"
          :class="{ 'img-audit__card--selected': selectedIds.includes(String(item.id || '')) }"
          data-role="image-audit-card"
        >
          <div class="img-audit__stage">
            <div class="img-audit__check" @click.stop>
              <NCheckbox
                :checked="selectedIds.includes(String(item.id || ''))"
                data-role="image-select-checkbox"
                @update:checked="(v: boolean) => toggleSelect(String(item.id || ''), v)"
              />
            </div>
            <NTag
              size="tiny"
              :type="statusTagType(String(item.audit_status || ''))"
              class="img-audit__badge"
            >
              {{ String(item.audit_label || item.audit_status || '未知') }}
            </NTag>

            <button
              type="button"
              class="img-audit__preview-btn"
              :aria-label="`查看大图 ${item.file_name || item.id}`"
              data-role="image-preview-trigger"
              @click="openPreview(item)"
            >
              <img
                v-if="item.url"
                :src="String(item.url)"
                :alt="String(item.file_name || item.id || '')"
                class="img-audit__thumb"
                loading="lazy"
              >
              <span v-else class="img-audit__placeholder">无预览图</span>
            </button>
          </div>

          <div class="img-audit__body">
            <p class="img-audit__name" :title="String(item.file_name || item.object_key || '-')">
              {{ String(item.file_name || '-') }}
            </p>
            <p class="img-audit__meta tabular-nums" :title="String(item.object_key || '')">
              <span>#{{ shortId(String(item.user_id || '')) }}</span>
              <span>·</span>
              <span>{{ formatDateTime(String(item.created_at || '')) }}</span>
            </p>
          </div>

          <div class="img-audit__actions">
            <template v-if="queue === 'open'">
              <NButton
                size="tiny"
                type="primary"
                tertiary
                :loading="isBusy(String(item.id || ''))"
                :disabled="!item.id || isBusy(String(item.id || '')) || batchBusy"
                @click="handleAudit(item, 'approve')"
              >
                放行
              </NButton>
              <NButton
                size="tiny"
                type="warning"
                tertiary
                :disabled="!item.id || isBusy(String(item.id || '')) || batchBusy"
                @click="handleAudit(item, 'reject')"
              >
                驳回
              </NButton>
            </template>
            <NButton
              size="tiny"
              type="error"
              quaternary
              :disabled="!item.id || isBusy(String(item.id || '')) || batchBusy"
              @click="removeImage(item)"
            >
              删除
            </NButton>
          </div>
        </article>
      </div>
    </NSpin>

    <!-- 完整页码分页 -->
    <div v-if="total > 0" class="img-audit__pager">
      <NPagination
        v-model:page="page"
        :item-count="total"
        :page-size="PAGE_SIZE"
        show-quick-jumper
      />
    </div>
  </NCard>

  <!-- Lightbox 大图预览弹窗 -->
  <NModal
    v-model:show="previewVisible"
    preset="card"
    :title="previewItem?.file_name || '图片预览'"
    class="img-lightbox"
    style="width: min(860px, 94vw)"
  >
    <div v-if="previewItem" class="img-lightbox__body">
      <div class="img-lightbox__stage">
        <img
          v-if="previewItem.url"
          :src="String(previewItem.url)"
          :alt="String(previewItem.file_name || previewItem.id || '')"
          class="img-lightbox__img"
        >
        <span v-else class="img-audit__placeholder">图片地址不可用</span>
      </div>

      <dl class="img-lightbox__meta">
        <div>
          <dt>状态</dt>
          <dd>
            <NTag size="small" :type="statusTagType(String(previewItem.audit_status || ''))">
              {{ String(previewItem.audit_label || previewItem.audit_status || '未知') }}
            </NTag>
          </dd>
        </div>
        <div>
          <dt>上传者</dt>
          <dd class="font-mono">{{ String(previewItem.user_id || '-') }}</dd>
        </div>
        <div>
          <dt>上传时间</dt>
          <dd class="tabular-nums">{{ formatDateTime(String(previewItem.created_at || '')) }}</dd>
        </div>
        <div class="img-lightbox__meta-full">
          <dt>文件标识</dt>
          <dd class="font-mono break-all">{{ String(previewItem.object_key || '-') }}</dd>
        </div>
      </dl>
    </div>

    <template #footer>
      <div v-if="previewItem" class="img-lightbox__footer">
        <NButton size="small" @click="previewVisible = false">关闭</NButton>
        <NSpace :size="8">
          <template v-if="queue === 'open'">
            <NButton
              size="small"
              type="primary"
              :loading="isBusy(String(previewItem.id || ''))"
              :disabled="!previewItem.id || isBusy(String(previewItem.id || '')) || batchBusy"
              @click="handleAudit(previewItem, 'approve')"
            >
              放行
            </NButton>
            <NButton
              size="small"
              type="warning"
              secondary
              :disabled="!previewItem.id || isBusy(String(previewItem.id || '')) || batchBusy"
              @click="handleAudit(previewItem, 'reject')"
            >
              驳回
            </NButton>
          </template>
          <NButton
            size="small"
            type="error"
            secondary
            :disabled="!previewItem.id || isBusy(String(previewItem.id || '')) || batchBusy"
            @click="removeImage(previewItem)"
          >
            删除
          </NButton>
        </NSpace>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.img-audit__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.img-audit__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.img-audit__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.img-audit__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1rem;
  margin-bottom: 1rem;
}

.img-audit__tabs-wrap {
  width: 220px;
  max-width: 100%;
}

.img-audit__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem;
}

.img-audit__search {
  width: 220px;
  max-width: 100%;
}

.img-audit__select-all {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  cursor: pointer;
  user-select: none;
}

.img-audit__batch-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
  padding: 0.625rem 0.875rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.img-audit__batch-count {
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 500;
}

.img-audit__grid {
  display: grid;
  gap: 0.875rem;
  grid-template-columns: repeat(auto-fill, minmax(215px, 1fr));
}

.img-audit__card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  transition: border-color var(--motion-fast) var(--motion-ease);
}

.img-audit__card--selected {
  border-color: var(--color-focus);
  box-shadow: 0 0 0 1px var(--color-focus-soft);
}

.img-audit__stage {
  position: relative;
  aspect-ratio: 4 / 3;
  overflow: hidden;
  border-bottom: 1px solid var(--color-line-faint);
  background: var(--color-bg-subtle);
}

.img-audit__check {
  position: absolute;
  top: 0.5rem;
  left: 0.5rem;
  z-index: 2;
  display: inline-flex;
  padding: 2px;
  border-radius: var(--radius-sm);
  background: var(--color-surface-glass);
}

.img-audit__badge {
  position: absolute;
  top: 0.5rem;
  right: 0.5rem;
  z-index: 2;
}

.img-audit__preview-btn {
  display: flex;
  width: 100%;
  height: 100%;
  padding: 0.5rem;
  border: 0;
  background: transparent;
  align-items: center;
  justify-content: center;
  cursor: zoom-in;
}

.img-audit__thumb {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: contain;
  transition: transform var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .img-audit__preview-btn:hover .img-audit__thumb {
    transform: scale(1.03);
  }
}

.img-audit__placeholder {
  color: var(--color-ink-faint);
  font-size: 0.75rem;
}

.img-audit__body {
  padding: 0.625rem 0.75rem 0.375rem;
  min-width: 0;
}

.img-audit__name {
  margin: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.img-audit__meta {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  margin: 0.25rem 0 0;
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.6875rem;
  white-space: nowrap;
}

.img-audit__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 0.375rem;
  margin-top: auto;
  padding: 0.5rem 0.75rem 0.625rem;
  border-top: 1px solid var(--color-line-faint);
}

.img-audit__pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1.25rem;
}

.img-lightbox__body {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.img-lightbox__stage {
  display: flex;
  min-height: 240px;
  max-height: 66vh;
  padding: 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
  align-items: center;
  justify-content: center;
}

.img-lightbox__img {
  display: block;
  max-width: 100%;
  max-height: 62vh;
  object-fit: contain;
}

.img-lightbox__meta {
  display: grid;
  margin: 0;
  gap: 0.5rem 1rem;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
}

.img-lightbox__meta > div {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.img-lightbox__meta-full {
  grid-column: 1 / -1;
}

.img-lightbox__meta dt {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.img-lightbox__meta dd {
  margin: 0;
  color: var(--color-ink);
  font-size: 0.8125rem;
}

.img-lightbox__footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}
</style>
