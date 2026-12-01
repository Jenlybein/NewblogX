<script setup lang="ts">
import { computed } from "vue";
import OutlineTree from "~/components/outline/OutlineTree.vue";
import ProfileEmptyState from "~/components/profile/ProfileEmptyState.vue";
import { useOutlineCollapsed } from "~/composables/useOutlineCollapsed";
import { getProjectDetail } from "~/services/project";
import { projectOutlineView } from "~/utils/project";
import type { OutlineNode } from "~/utils/outlineTree";

/**
 * 项目详情（票 219：详情页 = 目录页，决定清单 A7–A8；项目入口文案一律写「项目」）。
 *
 * 渲染边界：不进 SSR 白名单（与列表页、合集、搜索页同一处理，ADR-0016）。
 *
 * 后端返回的是与合集同构的嵌套目录树；文件夹可展开 / 收起、文章节点带
 * `?from=project:<id>` 打开阅读页，层级只由缩进表达（不再有「第 N 篇」）。
 * 折叠状态按树存在 localStorage，刷新或返回后保持。
 *
 * 未展示的项目后端按**不存在**返回错误：这里把错误渲染成中性空态，而不是
 * "0 篇文章"——后者会让读者以为项目是空的，也容易把内部状态说破。
 * 树里的失效行后端已过滤；封面回退由后端算好，前端不另写一份。
 *
 * 地标口径（票 434）：详情页与列表页共用 default 布局，页面内不再自带 main，
 * 全站唯一的正文地标在布局层。
 */
const route = useRoute();
const projectId = computed(() => String(route.params.id ?? ""));

// 折叠状态不依赖取数，先注册：async setup 里晚注册的生命周期钩子容易漏掉。
// 传 computed 而不是 `.value`：站内从 /projects/1 切到 /projects/2 时组件不重挂载，
// 折叠状态必须跟着路由参数换（票 225）。
const { collapsed, toggle, expandAll, collapseAll } = useOutlineCollapsed("project", projectId);

const { data, pending, error } = await useAsyncData(
  () => `reader-project-${projectId.value}`,
  () => getProjectDetail(projectId.value),
  { watch: [projectId] },
);

useSeoMeta({
  title: computed(() => data.value?.title || "项目"),
  description: computed(() => data.value?.description || "按项目成组阅读的文章。"),
});

const outlineView = computed(() => projectOutlineView(data.value));
const outlineNodes = computed(() => outlineView.value.nodes);
const articleCount = computed(() => outlineView.value.articleCount);
const description = computed(() => (data.value?.description ?? "").trim());

function collectFolderIds(nodes: OutlineNode[]): string[] {
  const ids: string[] = [];
  for (const node of nodes) {
    if (node.kind === 1 && node.id) ids.push(node.id);
    if (node.children?.length) ids.push(...collectFolderIds(node.children));
  }
  return ids;
}

const folderIds = computed(() => collectFolderIds(outlineNodes.value));
const allFoldersCollapsed = computed(
  () => folderIds.value.length > 0 && folderIds.value.every((id) => collapsed.value.has(id)),
);

function handleToggleAllFolders() {
  if (allFoldersCollapsed.value) {
    expandAll();
  } else {
    collapseAll(folderIds.value);
  }
}
const emptyTitle = computed(() => (error.value ? "项目不存在" : "这个项目还没有文章"));
const emptyDescription = computed(() =>
  error.value ? "这个项目暂时无法访问。" : "管理员还没有把文章收录进这个项目。",
);
</script>

<template>
  <section class="page-shell project-detail" :class="{ 'project-detail--split': outlineNodes.length }">
    <header class="project-detail__header">
      <NuxtLink to="/projects" class="project-detail__back">
        <span class="project-detail__back-arrow" aria-hidden="true">←</span>
        <span>返回项目</span>
      </NuxtLink>

      <h1 class="project-detail__title">{{ data?.title || "项目" }}</h1>
      <p v-if="description" class="project-detail__lede">{{ description }}</p>
      <div v-if="articleCount || folderIds.length" class="project-detail__meta-bar">
        <p v-if="articleCount" class="project-detail__meta">共 {{ articleCount }} 篇</p>
        <button
          v-if="folderIds.length"
          type="button"
          class="project-detail__toggle-all"
          data-role="outline-toggle-all"
          @click="handleToggleAllFolders"
        >
          {{ allFoldersCollapsed ? "全部展开" : "全部收起" }}
        </button>
      </div>
    </header>

    <OutlineTree
      v-if="outlineNodes.length"
      class="project-detail__outline"
      data-project-outline="true"
      :nodes="outlineNodes"
      kind="project"
      :owner-id="projectId"
      :collapsed="collapsed"
      @toggle="toggle"
    />

    <ProfileEmptyState
      v-else
      :title="emptyTitle"
      :description="emptyDescription"
      :pending="pending"
      size="lg"
    />
  </section>
</template>

<style scoped>
.project-detail {
  padding-top: 2rem;
  padding-bottom: 4rem;
}

.project-detail__header {
  max-width: 44rem;
  margin-bottom: 2rem;
}

/* 显式带上 `a` 前缀：链接色只允许用在文字链接上（设计门禁按选择器判定）。 */
a.project-detail__back {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  min-height: 2.75rem;
  margin-bottom: 0.5rem;
  color: var(--color-link);
  font-size: 0.875rem;
  text-decoration: none;
  transition: transform var(--motion-fast) var(--motion-ease);
}

.project-detail__back-arrow {
  display: inline-block;
  transition: transform var(--motion-fast) var(--motion-ease);
}

a.project-detail__back:active {
  transform: scale(0.97);
}

@media (hover: hover) and (pointer: fine) {
  a.project-detail__back:hover {
    text-decoration: underline;
    text-underline-offset: 0.2em;
  }

  a.project-detail__back:hover .project-detail__back-arrow {
    transform: translateX(-2px);
  }
}

.project-detail__title {
  margin: 0 0 0.75rem;
  color: var(--color-ink);
  font-family: var(--font-title);
  font-size: clamp(1.875rem, 4vw, 2.5rem);
  line-height: var(--type-leading-lg);
  letter-spacing: var(--type-tracking-lg);
}

.project-detail__lede {
  margin: 0 0 0.75rem;
  color: var(--color-ink-muted);
  font-size: 0.9375rem;
  line-height: 1.7;
}

.project-detail__meta-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem 1.25rem;
}

.project-detail__meta {
  margin: 0;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  letter-spacing: 0.08em;
}

.project-detail__toggle-all {
  display: inline-flex;
  align-items: center;
  min-height: 2.75rem;
  padding: 0 0.25rem;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  cursor: pointer;
  transition:
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.project-detail__toggle-all:active {
  transform: scale(0.97);
}

@media (hover: hover) and (pointer: fine) {
  .project-detail__toggle-all:hover {
    color: var(--color-ink);
    text-decoration: underline;
    text-underline-offset: 0.2em;
  }
}

.project-detail__outline {
  max-width: 48rem;
}

@media (min-width: 1024px) {
  .project-detail--split {
    display: grid;
    grid-template-columns: minmax(15rem, 21rem) minmax(0, 1fr);
    gap: clamp(2.5rem, 5vw, 4.5rem);
    align-items: start;
  }

  .project-detail--split .project-detail__header {
    position: sticky;
    top: calc(var(--site-header-height) + 2rem);
    max-width: none;
    margin-bottom: 0;
  }

  .project-detail--split .project-detail__outline {
    max-width: none;
    padding-top: 0.5rem;
  }
}

@media (prefers-reduced-motion: reduce) {
  a.project-detail__back,
  .project-detail__back-arrow,
  .project-detail__toggle-all {
    transition: none;
  }

  a.project-detail__back:active,
  a.project-detail__back:hover .project-detail__back-arrow,
  .project-detail__toggle-all:active {
    transform: none;
  }
}

.project-detail :is(a, button, [tabindex]):focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}
</style>
