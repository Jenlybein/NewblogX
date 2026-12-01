<script setup lang="ts">
/**
 * 标签卡（票 346）：拖拽分支与过滤分支共用。
 *
 * 底栏精简为状态开关 + 编辑/删除图标按钮，去掉冗余 `#sort`，避免卡片拥挤。
 */
import { IconPencil, IconTrash } from '@tabler/icons-vue'
import { NButton, NSwitch } from 'naive-ui'
import type { TagListItem } from '~/types/api'

withDefaults(defineProps<{
  row: TagListItem
  draggable?: boolean
  toggling?: boolean
}>(), {
  draggable: false,
  toggling: false,
})

const emit = defineEmits<{
  edit: []
  toggle: []
  remove: []
}>()
</script>

<template>
  <article
    class="tag-card"
    :class="{ 'tag-card--disabled': row.is_enabled === false }"
    :data-role="`tag-card-${row.id}`">
    <header class="tag-card__head">
      <span v-if="draggable" class="tag-card__grip" title="拖动调整顺序" aria-hidden="true">⠿</span>
      <strong class="tag-card__title" data-role="tag-title">{{ row.title || '（无标题）' }}</strong>
      <span class="tag-card__count tabular-nums" data-role="tag-article-count">{{ row.article_count ?? 0 }} 篇</span>
    </header>

    <p v-if="row.description" class="tag-card__desc">{{ row.description }}</p>

    <footer class="tag-card__foot">
      <div class="tag-card__switch-wrap">
        <NSwitch
          size="small"
          :value="row.is_enabled !== false"
          :loading="toggling"
          :aria-label="row.is_enabled === false ? '当前停用，点击启用' : '当前启用，点击停用'"
          :data-role="row.is_enabled === false ? 'tag-enable' : 'tag-disable'"
          @update:value="emit('toggle')" />
        <span class="tag-card__state" data-role="tag-status">
          {{ row.is_enabled === false ? '停用' : '启用' }}
        </span>
      </div>

      <div class="tag-card__actions">
        <NButton
          size="tiny"
          quaternary
          circle
          data-role="tag-edit"
          aria-label="编辑标签"
          title="编辑"
          @click="emit('edit')">
          <template #icon><IconPencil :size="14" aria-hidden="true" /></template>
        </NButton>
        <NButton
          size="tiny"
          quaternary
          circle
          type="error"
          data-role="tag-delete"
          aria-label="删除标签"
          title="删除"
          @click="emit('remove')">
          <template #icon><IconTrash :size="14" aria-hidden="true" /></template>
        </NButton>
      </div>
    </footer>
  </article>
</template>

<style scoped>
.tag-card__switch-wrap {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.tag-card__state {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}
</style>
