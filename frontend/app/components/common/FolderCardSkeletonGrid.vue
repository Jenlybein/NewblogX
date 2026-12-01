<script setup lang="ts">
/**
 * 合集 / 项目列表客户端首屏加载骨架（与 FolderCard 321/221 比例及 4 列网格严格同形），
 * 避免 ssr: false 页面在数据到达前先画居中空态框、到达后再跳成多列网格（CLS）。
 */
withDefaults(defineProps<{ count?: number }>(), { count: 8 });
</script>

<template>
  <ul class="folder-skeleton-grid" aria-busy="true" aria-label="正在加载专题列表">
    <li v-for="index in count" :key="index" class="folder-skeleton-card" aria-hidden="true">
      <span class="folder-skeleton-card__stage" />
      <span class="folder-skeleton-card__body">
        <span class="folder-skeleton-card__title" />
        <span class="folder-skeleton-card__line" />
        <span class="folder-skeleton-card__meta" />
      </span>
    </li>
  </ul>
</template>

<style scoped>
.folder-skeleton-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 2.75rem 1.75rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.folder-skeleton-card {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 0.875rem;
}

.folder-skeleton-card__stage {
  display: block;
  width: 100%;
  aspect-ratio: 321 / 221;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-xl);
  background: var(--color-bg-subtle);
  animation: folder-skeleton-pulse 1.6s ease-in-out infinite;
}

.folder-skeleton-card__body {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0 0.125rem;
}

.folder-skeleton-card__title,
.folder-skeleton-card__line,
.folder-skeleton-card__meta {
  display: block;
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
  animation: folder-skeleton-pulse 1.6s ease-in-out infinite;
}

.folder-skeleton-card__title {
  width: 68%;
  height: 1.125rem;
}

.folder-skeleton-card__line {
  width: 92%;
  height: 0.875rem;
}

.folder-skeleton-card__meta {
  width: 34%;
  height: 0.75rem;
}

@keyframes folder-skeleton-pulse {
  0%,
  100% {
    opacity: 0.55;
  }

  50% {
    opacity: 0.9;
  }
}

@media (prefers-reduced-motion: reduce) {
  .folder-skeleton-card__stage,
  .folder-skeleton-card__title,
  .folder-skeleton-card__line,
  .folder-skeleton-card__meta {
    animation: none;
    opacity: 0.72;
  }
}

@media (max-width: 1120px) {
  .folder-skeleton-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .folder-skeleton-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 2rem 1.25rem;
  }
}

@media (max-width: 440px) {
  .folder-skeleton-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
