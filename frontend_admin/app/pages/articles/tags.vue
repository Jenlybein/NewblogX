<script setup lang="ts">
/**
 * 标签管理页（票 322）：挂在「文章管理」下。
 *
 * 顶栏已呈现页面标题，这里直接挂载 `TagManager`，避免标题重复堆叠。
 */
import TagManager from '~/components/articles/TagManager.vue'
</script>

<template>
  <TagManager />
</template>
