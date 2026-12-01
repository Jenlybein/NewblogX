<script setup lang="ts">
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'

withDefaults(
  defineProps<{
    /** 设置项标题。 */
    label: string
    /** 可选的圆圈 i 悬浮/聚焦规则说明。 */
    tip?: string
    /** 可选的简短行内补充说明（不替代圆圈 i 承载长规则）。 */
    description?: string
    /** 可选的关联控件 ID，提供时渲染为 <label :for="forId">。 */
    forId?: string
    /** 纵向对齐方式：常规控件居中，多行文本框或组合项顶对齐。 */
    align?: 'center' | 'start'
    /** 是否显示底部分隔线（最后一行自动隐藏）。 */
    bordered?: boolean
  }>(),
  {
    tip: '',
    description: '',
    forId: '',
    align: 'center',
    bordered: true,
  },
)
</script>

<template>
  <div
    class="admin-setting-row"
    :class="{
      'admin-setting-row--start': align === 'start',
      'admin-setting-row--borderless': !bordered,
    }"
  >
    <div class="admin-setting-row__meta">
      <div class="admin-setting-row__head">
        <label v-if="forId" :for="forId" class="admin-setting-row__label">{{ label }}</label>
        <span v-else class="admin-setting-row__label">{{ label }}</span>
        <AdminInfoTip v-if="tip" :text="tip" />
        <slot name="label-extra" />
      </div>
      <p v-if="description || $slots.description" class="admin-setting-row__desc">
        <slot name="description">{{ description }}</slot>
      </p>
    </div>

    <div class="admin-setting-row__control">
      <slot />
    </div>
  </div>
</template>
