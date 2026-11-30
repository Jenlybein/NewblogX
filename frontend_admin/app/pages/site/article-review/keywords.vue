<script setup lang="ts">
/**
 * 关键词命中处理页（`/site/article-review/keywords`，2026-11-28）。
 *
 * 页面本身只是壳：真正的表单在 `SettingsHitDisposition`（与其它设置页同构，
 * 便于菜单「有页面文件 ↔ 设定项」对账）。
 */
import SettingsHitDisposition from '~/components/settings/SettingsHitDisposition.vue'
</script>

<template>
  <SettingsHitDisposition />
</template>
