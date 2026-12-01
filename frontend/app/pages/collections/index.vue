<script setup lang="ts">
import { computed } from "vue";
import FolderCardSkeletonGrid from "~/components/common/FolderCardSkeletonGrid.vue";
import GroupedReaderList from "~/components/common/GroupedReaderList.vue";
import ProfileEmptyState from "~/components/profile/ProfileEmptyState.vue";
import { getCollectionGroups, getCollections } from "~/services/collection";
import { collectionCardView } from "~/utils/collection";

/**
 * 合集列表（读者站顶栏第四项的落地页）。
 *
 * 渲染边界：本页与详情页都**不进 SSR 白名单**（与搜索页一致，ADR-0016），
 * 由 shared/readerRenderingBoundary.ts 的 CLIENT_ONLY_PATTERNS 声明。
 *
 * 可见性完全由后端决定：只返回"展示中"的合集，且已过滤掉没有公开文章的合集。
 * 前端不重复判断——两处判据一旦分叉，就会出现"列表里有卡片、点进去 404"。
 *
 * 卡片是文件夹形态（票 293）：网格与卡片都由共用组件 `FolderCardList` 提供；
 * 票 353 起外面再套一层 `GroupedReaderList`（按分组分段，未分组作为尾块），
 * 本页仍不自带任何卡片或网格样式。
 *
 * 地标口径（票 434）：页面内不再自带 main —— 全站唯一的正文地标在布局层
 * （`layouts/default.vue`），第二层地标会让 skip link 与读屏地标指错地方。
 */
const { data, pending, error } = await useAsyncData(
  "reader-collections",
  () => getCollections(1, 24),
  { default: () => ({ list: [], count: 0 }) },
);

// 分组读面（票 353）：只决定"谁和谁在一起、谁在前"。读失败不影响列表 ——
// 分组是排版信息，缺了它退回一个平铺网格即可，不该让整页变成错误态。
const { data: groups } = await useAsyncData(
  "reader-collection-groups",
  () => getCollectionGroups().catch(() => null),
  { default: () => null },
);

useSeoMeta({
  title: "合集",
  description: "按主题成组阅读的系列文章。",
});

const cards = computed(() => (data.value?.list ?? []).map(collectionCardView));
const emptyTitle = computed(() => (error.value ? "合集暂时打不开" : "还没有合集"));
const emptyDescription = computed(() =>
  error.value
    ? "请稍后重试。合集由管理员编排，暂不可读不影响其它页面。"
    : "管理员还没有发布任何合集。合集会把同一主题的文章按顺序串起来。",
);
</script>

<template>
  <section class="page-shell collection-page">
    <header class="collection-page__header">
      <h1 class="collection-page__title">
        <span class="collection-page__title-zh">合集</span>
        <span class="collection-page__title-en" lang="en">Collections.</span>
      </h1>
      <p v-if="cards.length" class="collection-page__count">{{ cards.length }} 个专题</p>
    </header>

    <GroupedReaderList v-if="cards.length" :cards="cards" :groups="groups" label="专题" />

    <FolderCardSkeletonGrid v-else-if="pending" :count="8" />

    <ProfileEmptyState
      v-else
      :title="emptyTitle"
      :description="emptyDescription"
      :pending="false"
      size="lg"
    />
  </section>
</template>

<style scoped>
.collection-page {
  padding-top: 2rem;
  padding-bottom: 4rem;
}

.collection-page__header {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 1rem;
  margin-bottom: 2.5rem;
}

/* 独立杂志双衬线刊头（Option 01）：中文思源宋体 600 斜体 + 英文 Playfair Display 400 斜体。 */
.collection-page__title {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.36em;
  margin: 0;
  color: var(--color-ink);
  font-size: clamp(2.75rem, 6vw, 4.25rem);
  line-height: var(--type-leading-lg);
}

.collection-page__title-zh {
  font-family: var(--font-editorial);
  font-style: italic;
  font-synthesis: style;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.collection-page__title-en {
  color: var(--color-ink-faint);
  font-family: var(--font-wordmark);
  font-style: italic;
  font-weight: 400;
  font-size: 0.8em;
  letter-spacing: -0.01em;
}

.collection-page__count {
  margin: 0 0 0 auto;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  letter-spacing: 0.12em;
  text-transform: uppercase;
}

/* 卡片与网格由共用组件 FolderCardList 提供（票 293）：两页不再各写一份卡片样式。 */
</style>
