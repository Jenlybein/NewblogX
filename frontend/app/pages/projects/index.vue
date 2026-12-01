<script setup lang="ts">
import { computed } from "vue";
import FolderCardSkeletonGrid from "~/components/common/FolderCardSkeletonGrid.vue";
import GroupedReaderList from "~/components/common/GroupedReaderList.vue";
import ProfileEmptyState from "~/components/profile/ProfileEmptyState.vue";
import { getProjectGroups, getProjects } from "~/services/project";
import { projectCardView } from "~/utils/project";

/**
 * 项目列表（读者站「项目」入口的落地页，票 193）。
 *
 * 渲染边界：本页与详情页都**不进 SSR 白名单**（与合集、搜索页一致，ADR-0016）,
 * 由 shared/readerRenderingBoundary.ts 的 CLIENT_ONLY_PATTERNS 声明。
 *
 * 可见性完全由后端决定：只返回"展示中"的项目，篇数只算仍公开的文章，
 * 封面为空时后端已回退到首篇公开文章的封面。前端不重复判断——两处判据一旦
 * 分叉，就会出现"列表里有卡片、点进去 404"。
 *
 * 与「合集」并列但**不共用数据**；本页内部文案一律写「项目」，不混用「合集」。
 * 卡片与网格由共用组件 `FolderCardList` 提供（票 293）；票 353 起外面再套一层
 * `GroupedReaderList`。地标口径（票 434）：页面内不再自带 main —— 全站唯一的
 * 正文地标在布局层（`layouts/default.vue`）。
 */
// 分组读面（票 353）：与合集同一形状、同一套语义（含"不渲染未分组标题"）。
const { data: groups } = await useAsyncData(
  "reader-project-groups",
  () => getProjectGroups().catch(() => null),
  { default: () => null },
);

const { data, pending, error } = await useAsyncData(
  "reader-projects",
  () => getProjects(1, 24),
  { default: () => ({ list: [], count: 0 }) },
);

useSeoMeta({
  title: "项目",
  description: "按项目成组阅读的文章。",
});

const cards = computed(() => (data.value?.list ?? []).map(projectCardView));
const emptyTitle = computed(() => (error.value ? "项目暂时打不开" : "还没有项目"));
const emptyDescription = computed(() =>
  error.value
    ? "请稍后重试。项目由管理员编排，暂不可读不影响其它页面。"
    : "管理员还没有公开任何项目。项目会把同一主题的文章按顺序串起来。",
);
</script>

<template>
  <section class="page-shell project-page">
    <header class="project-page__header">
      <h1 class="project-page__title">
        <span class="project-page__title-zh">项目</span>
        <span class="project-page__title-en" lang="en">Projects.</span>
      </h1>
      <p v-if="cards.length" class="project-page__count">{{ cards.length }} 个项目</p>
    </header>

    <GroupedReaderList v-if="cards.length" :cards="cards" :groups="groups" label="项目" list-role="project" />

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
.project-page {
  padding-top: 2rem;
  padding-bottom: 4rem;
}

.project-page__header {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 1rem;
  margin-bottom: 2.5rem;
}

/* 与合集页同源的独立杂志双衬线刊头（Option 01）。 */
.project-page__title {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.36em;
  margin: 0;
  color: var(--color-ink);
  font-size: clamp(2.75rem, 6vw, 4.25rem);
  line-height: var(--type-leading-lg);
}

.project-page__title-zh {
  font-family: var(--font-editorial);
  font-style: italic;
  font-synthesis: style;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.project-page__title-en {
  color: var(--color-ink-faint);
  font-family: var(--font-wordmark);
  font-style: italic;
  font-weight: 400;
  font-size: 0.8em;
  letter-spacing: -0.01em;
}

.project-page__count {
  margin: 0 0 0 auto;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  letter-spacing: 0.12em;
  text-transform: uppercase;
}

/* 卡片与网格由共用组件 FolderCardList 提供（票 293）：两页不再各写一份卡片样式。 */
</style>
