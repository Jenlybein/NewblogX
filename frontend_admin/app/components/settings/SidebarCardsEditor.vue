<script setup lang="ts">
/**
 * 右栏卡片管理器。
 *
 * 五类操作（新增 / 删除 / 拖动排序 / 改标题 / 启停）都作用在同一份草稿上，
 * 点「保存右栏卡片」时整表提交：列表顺序就是读者站顺序，停用项也一起提交，
 * 所以停用只影响读者侧渲染、不会把配置删掉。
 *
 * 纯函数都在 `~/utils/sidebarCardsAdmin`：组件不自己推导顺序、标题回退与数量上限，
 * 保证后台表单与后端整表保存的校验口径只有一处。
 */
import { computed, onMounted, ref } from 'vue'
import {
  NAlert,
  NButton,
  NInput,
  NSelect,
  NSwitch,
  NTag,
  useMessage,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { getAdminSidebarCards, updateAdminSidebarCards } from '~/services/admin'
import SidebarRichTextEditor from '~/components/settings/SidebarRichTextEditor.vue'
import SidebarCardsPreview from '~/components/settings/SidebarCardsPreview.vue'
import {
  SIDEBAR_CARD_KIND_OPTIONS,
  SIDEBAR_CARD_MAX_COUNT,
  addSidebarCardDraft,
  effectiveSidebarCardTitle,
  moveSidebarCardDraft,
  removeSidebarCardDraft,
  renameSidebarCardDraft,
  sidebarCardDraftErrors,
  sidebarCardDrafts,
  sidebarCardKindLabel,
  toSidebarCardsSavePayload,
  toggleSidebarCardDraft,
  updateSidebarCardContent,
} from '~/utils/sidebarCardsAdmin'
import type { SidebarCardDraft, SidebarCardKind } from '~/utils/sidebarCardsAdmin'

const message = useMessage()
const loading = ref(false)
const saving = ref(false)
const drafts = ref<SidebarCardDraft[]>([])
const baselinePayload = ref('')
const newKind = ref<SidebarCardKind>('hot_articles')
// 拖拽源的下标：只在一次拖拽期间有效，放下后清空。
const dragIndex = ref<number | null>(null)

const errors = computed(() => sidebarCardDraftErrors(drafts.value))
const hasUnsavedChanges = computed(
  () =>
    baselinePayload.value !== '' &&
    JSON.stringify(toSidebarCardsSavePayload(drafts.value)) !== baselinePayload.value,
)

async function load() {
  loading.value = true
  try {
    const data = await getAdminSidebarCards()
    const nextDrafts = sidebarCardDrafts(data.list)
    drafts.value = nextDrafts
    baselinePayload.value = JSON.stringify(toSidebarCardsSavePayload(nextDrafts))
  } catch {
    message.error('右栏卡片加载失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function addCard() {
  drafts.value = addSidebarCardDraft(drafts.value, newKind.value)
}

function removeCard(key: string) {
  drafts.value = removeSidebarCardDraft(drafts.value, key)
}

function renameCard(key: string, title: string) {
  drafts.value = renameSidebarCardDraft(drafts.value, key, title)
}

function changeContent(key: string, content: string) {
  drafts.value = updateSidebarCardContent(drafts.value, key, content)
}

function toggleCard(key: string, enabled: boolean) {
  drafts.value = toggleSidebarCardDraft(drafts.value, key, enabled)
}

function moveCard(from: number, to: number) {
  drafts.value = moveSidebarCardDraft(drafts.value, from, to)
}

/** 空标题时的占位提示：保存后读者侧看到的就是这个默认标题。 */
function placeholderOf(draft: SidebarCardDraft): string {
  return effectiveSidebarCardTitle(draft.kind, '')
}

function canMoveUp(index: number): boolean {
  return index > 0
}

function canMoveDown(index: number): boolean {
  return index < drafts.value.length - 1
}

function onDragStart(index: number, event: DragEvent) {
  dragIndex.value = index
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('text/plain', String(index))
  }
}

function onDrop(index: number) {
  const from = dragIndex.value
  dragIndex.value = null
  if (from === null || from === index) return
  moveCard(from, index)
}

function onDragEnd() {
  dragIndex.value = null
}

async function save() {
  if (errors.value.length > 0) {
    message.error(errors.value[0]!)
    return
  }
  saving.value = true
  try {
    await updateAdminSidebarCards(toSidebarCardsSavePayload(drafts.value))
    message.success('右栏卡片已保存')
    // 回读服务端整表：标题回退、顺序号与 id 都以服务端为准，避免本地状态与服务端分叉。
    await load()
  } catch {
    message.error('右栏卡片保存失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="sidebar-cards-layout" data-role="sidebar-cards-editor">
    <div class="sidebar-cards-main">
      <div class="admin-card sidebar-toolbar">
        <div class="sidebar-toolbar__left">
          <NSelect
            v-model:value="newKind"
            :options="SIDEBAR_CARD_KIND_OPTIONS"
            class="sidebar-toolbar__select"
            aria-label="新卡种类"
            data-role="kind-select"
          />
          <NButton
            secondary
            :disabled="drafts.length >= SIDEBAR_CARD_MAX_COUNT"
            data-role="add"
            @click="addCard"
          >
            新增卡片
          </NButton>
          <span class="sidebar-toolbar__count">{{ drafts.length }} / {{ SIDEBAR_CARD_MAX_COUNT }} 张</span>
          <AdminInfoTip
            text="右栏卡片按此处顺序在读者站首页渲染；停用仅隐藏读者侧展示并保留配置。拖动卡片或点上移/下移调序后，点击「保存右栏卡片」整表生效。"
          />
        </div>

        <div class="sidebar-toolbar__right">
          <span v-if="hasUnsavedChanges" class="sidebar-toolbar__dirty" data-role="unsaved-indicator">
            有未保存改动
          </span>
          <NButton
            type="primary"
            :loading="saving"
            :disabled="loading"
            data-role="save"
            @click="save"
          >
            保存右栏卡片
          </NButton>
        </div>
      </div>

      <NAlert v-if="errors.length > 0" type="error" :bordered="false" data-role="errors">
        <ul class="list-disc pl-4">
          <li v-for="error in errors" :key="error">{{ error }}</li>
        </ul>
      </NAlert>

      <div v-if="drafts.length === 0" class="admin-card sidebar-empty" data-role="empty">
        还没有卡片，先新增一张。
      </div>

      <ul v-else class="sidebar-card-list">
        <li
          v-for="(draft, index) in drafts"
          :key="draft.key"
          data-card-row
          :data-key="draft.key"
          :data-kind="draft.kind"
          :data-enabled="draft.enabled ? 'true' : 'false'"
          :data-index="index"
          draggable="true"
          class="admin-card sidebar-card-row"
          :class="{ 'sidebar-card-row--disabled': !draft.enabled }"
          @dragstart="onDragStart(index, $event)"
          @dragover.prevent
          @drop.prevent="onDrop(index)"
          @dragend="onDragEnd"
        >
          <div class="sidebar-card-row__head" data-role="card-row-head">
            <span class="sidebar-card-row__handle" aria-hidden="true" data-role="drag-handle">⠿</span>
            <span class="sidebar-card-row__index" data-role="sort-order">{{ index + 1 }}</span>
            <NTag size="small" :bordered="false" class="sidebar-card-row__kind">
              {{ sidebarCardKindLabel(draft.kind) }}
            </NTag>
            <NInput
              class="sidebar-card-row__title"
              :value="draft.title"
              :placeholder="placeholderOf(draft)"
              aria-label="卡片标题"
              data-role="title"
              @update:value="value => renameCard(draft.key, value)"
            />
            <NTag
              v-if="!draft.enabled"
              size="small"
              :bordered="false"
              class="sidebar-card-disabled-tag"
              data-role="disabled-hint"
            >
              已停用 · 读者侧不展示
            </NTag>
            <div class="sidebar-card-row__actions">
              <NSwitch
                :value="draft.enabled"
                aria-label="启用这张卡"
                data-role="enabled"
                @update:value="value => toggleCard(draft.key, value)"
              />
              <NButton
                size="small"
                quaternary
                :disabled="!canMoveUp(index)"
                data-role="move-up"
                @click="moveCard(index, index - 1)"
              >
                上移
              </NButton>
              <NButton
                size="small"
                quaternary
                :disabled="!canMoveDown(index)"
                data-role="move-down"
                @click="moveCard(index, index + 1)"
              >
                下移
              </NButton>
              <NButton
                size="small"
                type="error"
                quaternary
                data-role="remove"
                @click="removeCard(draft.key)"
              >
                删除
              </NButton>
            </div>
          </div>

          <!--
            富文本卡：正文编辑区紧跟在顶部单行控件之后，开关与排序按钮不落到底部。
          -->
          <div v-if="draft.kind === 'rich_text'" class="sidebar-card-row__richtext" data-role="rich-text-field">
            <SidebarRichTextEditor
              :model-value="draft.content"
              @update:model-value="value => changeContent(draft.key, value)"
            />
          </div>
        </li>
      </ul>
    </div>

    <aside class="sidebar-preview-column" data-role="sidebar-preview-column">
      <div class="sidebar-preview-head">
        <span class="sidebar-preview-head__title">实时预览</span>
        <AdminInfoTip
          text="按读者站首页右栏固定 310px 宽度实时渲染当前草稿，未保存改动立即反映；示例内容仅用于判断密度与顺序。"
        />
      </div>
      <SidebarCardsPreview :drafts="drafts" />
    </aside>
  </div>
</template>

<style scoped>
.sidebar-cards-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 1.5rem;
  align-items: start;
}

@media (min-width: 1120px) {
  .sidebar-cards-layout {
    grid-template-columns: minmax(0, 1fr) 310px;
  }

  .sidebar-preview-column {
    position: sticky;
    top: 1rem;
    align-self: start;
  }
}

.sidebar-cards-main {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 0.75rem;
}

.sidebar-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1rem;
  padding: 0.75rem 1rem;
}

.sidebar-toolbar__left,
.sidebar-toolbar__right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 0.625rem;
}

.sidebar-toolbar__select {
  width: 11rem;
}

.sidebar-toolbar__count,
.sidebar-toolbar__dirty {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  white-space: nowrap;
}

.sidebar-empty {
  padding: 1.5rem;
  color: var(--color-ink-muted);
  font-size: 0.875rem;
  text-align: center;
}

.sidebar-card-list {
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.sidebar-card-row {
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
  padding: 0.625rem 0.875rem;
}

.sidebar-card-row--disabled {
  border-style: dashed;
  border-color: var(--color-line);
  background: var(--color-bg-subtle);
}

.sidebar-card-row__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 0.625rem;
}

.sidebar-card-row__handle {
  flex: none;
  color: var(--color-ink-muted);
  cursor: grab;
  user-select: none;
}

.sidebar-card-row__index {
  width: 1.25rem;
  flex: none;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  text-align: center;
}

.sidebar-card-row__kind {
  flex: none;
}

.sidebar-card-row__title {
  min-width: 10rem;
  flex: 1 1 10rem;
}

.sidebar-card-disabled-tag {
  flex: none;
  color: var(--color-ink-muted);
}

.sidebar-card-row__actions {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 0.25rem;
  margin-left: auto;
}

.sidebar-card-row__richtext {
  width: 100%;
  border-top: 1px solid var(--color-line-faint);
  padding-top: 0.625rem;
}

.sidebar-preview-head {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.sidebar-preview-head__title {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}
</style>
