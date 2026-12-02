<script setup lang="ts">
/**
 * 右栏卡片管理页（ADR-0029 单组件约束）。
 *
 * 编辑与实时预览双栏布局全部收口在 `SidebarCardsEditor`，纯函数在
 * `~/utils/sidebarCardsAdmin`。
 */
import SidebarCardsEditor from '~/components/settings/SidebarCardsEditor.vue'
</script>

<template>
  <SidebarCardsEditor />
</template>
