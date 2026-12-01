<script setup lang="ts">
import FolderCard from "~/components/common/FolderCard.vue";
import type { CollectionCardView } from "~/utils/collection";

/**
 * 合集 / 项目列表的文件夹卡网格（票 293）。
 *
 * 为什么网格也收进共用组件：两页原本各写一份同形的卡片与网格样式，本票把
 * 「卡片 + 网格」一起收敛成一处，页面只剩页头与空态。
 *
 * 列数：桌面 **4 个一行**，给斜切毛玻璃前盖与 16:9 封面留足雕塑感与留白；
 * 中间断点逐级收列（3 / 2 / 1），不靠 auto-fill 的列宽上界猜。
 *
 * 卡片视图**复用既有的 `CollectionCardView`**：`ProjectCardView` 与它逐字段同形
 * （结构类型上互相兼容，两个列表页的 `cards` 都能直接传），本组件不再另立一份
 * 同形声明——多一份字段表，就多一处将来要跟着改的地方。
 */
defineProps<{ cards: CollectionCardView[] }>();
</script>

<template>
  <ul class="folder-card-grid">
    <FolderCard
      v-for="card in cards"
      :key="card.id"
      :href="card.href"
      :title="card.title"
      :description="card.description"
      :cover="card.cover"
      :meta="card.countLabel"
    />
  </ul>
</template>

<style scoped>
.folder-card-grid {
  display: grid;
  /* 桌面 4 列展台节奏：给斜切毛玻璃前盖与 16:9 封面足够的雕塑感与呼吸空间。 */
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 2.75rem 1.75rem;
  margin: 0;
  padding: 0;
  list-style: none;
}

.folder-card-grid :deep(.folder-card) {
  transition: opacity var(--motion-base) var(--motion-ease);
}

/* 桌面端画廊轻聚光：悬停某张文件夹时，同组其余卡片柔和退暗，视觉重心自然聚焦。 */
@media (hover: hover) and (pointer: fine) {
  .folder-card-grid:has(.folder-card:hover) :deep(.folder-card:not(:hover)) {
    opacity: 0.68;
  }
}

@media (prefers-reduced-motion: reduce) {
  .folder-card-grid :deep(.folder-card) {
    transition: none;
  }
}

@media (max-width: 1120px) {
  .folder-card-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .folder-card-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 2rem 1.25rem;
  }
}

@media (max-width: 440px) {
  .folder-card-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
