<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from "vue";

const uiStore = useUiStore();
const AuthModal = defineAsyncComponent(() => import("~/components/auth/AuthModal.vue"));
// 首次打开后锁存挂载状态：保留首屏懒加载零开销，同时让 NModal 关闭时能播完退场动画。
const hasOpened = ref(false);
watch(
  () => uiStore.authModalOpen,
  (open) => {
    if (open) hasOpened.value = true;
  },
  { immediate: true },
);
</script>

<template>
  <ClientOnly>
    <AuthModal v-if="hasOpened" />
  </ClientOnly>
</template>
