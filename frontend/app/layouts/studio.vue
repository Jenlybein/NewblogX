<script setup lang="ts">
import AppHeader from "~/components/layout/AppHeader.vue";
import DeferredAuthModal from "~/components/auth/DeferredAuthModal.vue";
import StudioSidebarNav from "~/components/studio/StudioSidebarNav.vue";

const siteStore = useSiteStore();

void siteStore.ensurePublicBootstrap();
</script>

<template>
  <div class="studio-layout-page min-h-screen">
    <AppHeader />
    <main class="page-shell">
      <div class="studio-layout">
        <StudioSidebarNav />
        <div class="min-w-0 space-y-5">
          <slot />
        </div>
      </div>
    </main>
    <DeferredAuthModal />
  </div>
</template>

<style scoped>
/* 页头是吸顶玻璃导航：锚点跳转与页内滚动都要给页头留位（ADR-0011 约束 8）。 */
.studio-layout-page {
  scroll-padding-top: calc(var(--site-header-height) + 0.5rem);
}
</style>
