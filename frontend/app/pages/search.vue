<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { NButton, NInput } from "naive-ui";
import ArticleFeedItem from "~/components/article/ArticleFeedItem.vue";
import ChipSelect from "~/components/common/ChipSelect.vue";
import LoadingSkeleton from "~/components/common/LoadingSkeleton.vue";
import ProfileEmptyState from "~/components/profile/ProfileEmptyState.vue";
import { useMotionPreference } from "~/composables/useMotionPreference";
import { getTagOptions, searchArticles, searchArticlesWithAi } from "~/services/search";
import { searchUsers, type PublicUserSearchItem } from "~/services/user";
import {
  SEARCH_ACTION_LABELS,
  resolveSearchEmptyState,
  type SearchAction,
} from "~/utils/searchState";

type SearchMode = "normal" | "ai";

const route = useRoute();
const router = useRouter();

useSeoMeta({
  title: "搜索文章",
  description: "通过关键词筛选或智能语义搜索查找公开文章。",
});

const key = ref("");
const sort = ref("1");
const tagId = ref("");
const mode = shallowRef<SearchMode>("normal");
const page = ref(1);
const totalPages = ref(1);
const totalResults = ref(0);
const requestError = shallowRef<unknown>(null);

function parsePage(value: unknown) {
  const parsed = typeof value === "string" && value ? Number(value) : 1;
  if (!Number.isFinite(parsed) || parsed < 1) {
    return 1;
  }
  return Math.floor(parsed);
}

function resolveSearchMode(value: unknown): SearchMode {
  return value === "ai" ? "ai" : "normal";
}

const committedQuery = computed(() => ({
  mode: resolveSearchMode(route.query.mode),
  key: typeof route.query.key === "string" ? route.query.key : "",
  sort: typeof route.query.sort === "string" ? route.query.sort : "1",
  tagId: typeof route.query.tag_ids === "string" ? route.query.tag_ids : "",
  page: resolveSearchMode(route.query.mode) === "ai" ? 1 : parsePage(route.query.page),
}));

watch(
  () => route.query,
  (query) => {
    const nextMode = resolveSearchMode(query.mode);
    mode.value = nextMode;
    key.value = typeof query.key === "string" ? query.key : "";
    sort.value = nextMode === "ai" ? "1" : typeof query.sort === "string" ? query.sort : "1";
    tagId.value = nextMode === "ai" ? "" : typeof query.tag_ids === "string" ? query.tag_ids : "";
    page.value = nextMode === "ai" ? 1 : parsePage(query.page);
  },
  { immediate: true },
);

// 标签与结果**并行发起**（ADR-0016 约束 6：不得先 await 标签再建分页器）。
// 标签不阻塞 setup：`useAsyncData` 立刻返回句柄，模板里用 `tagOptions` 响应式填充。
const { data: tagOptions } = useAsyncData("search-tags", () => getTagOptions().catch(() => []));

/**
 * 标签下拉的两种形态：
 * - `tagModel` 给 ChipSelect（单选绑 `string | null`，清空时是 null）；
 * - `tagChipOptions` 把服务端选项归一成 chip 组件要求的字符串值。
 *
 * `tagId` 内部仍用空串表示"全部标签"，这样查询参数与 URL 同步逻辑不用改。
 */
const tagModel = computed<string | null>({
  get: () => tagId.value || null,
  set: (value) => {
    tagId.value = typeof value === "string" ? value : "";
    if (!isAiMode.value && tagId.value !== committedQuery.value.tagId) {
      handleSearch();
    }
  },
});
const tagChipOptions = computed(() =>
  (tagOptions.value ?? []).map((option) => ({ label: option.label, value: String(option.value) })),
);

function formatRequestError(error: unknown) {
  if (error instanceof Error) {
    return error.message;
  }
  return String(error);
}

const searchPager = await usePagedResourceCache({
  cacheKey: () =>
    `search:${JSON.stringify({
      mode: committedQuery.value.mode,
      key: committedQuery.value.key.trim(),
      sort: committedQuery.value.mode === "normal" ? committedQuery.value.sort : undefined,
      tag_ids: committedQuery.value.mode === "normal" ? committedQuery.value.tagId : undefined,
    })}`,
  pageSize: () => 9,
  initialPage: () => committedQuery.value.page,
  // 结果区先出骨架、请求后台跑（ADR-0016 决策 3 / 约束 6）：首页搜索词换了也不卡住 setup。
  initialLoad: "background",
  fetchPage: async (nextPage, limit) => {
    try {
      requestError.value = null;
      if (committedQuery.value.mode === "ai" && !committedQuery.value.key.trim()) {
        totalPages.value = 1;
        totalResults.value = 0;
        return {
          items: [],
          hasMore: false,
        };
      }

      const payload =
        committedQuery.value.mode === "ai"
          ? await searchArticlesWithAi(committedQuery.value.key.trim())
          : await searchArticles({
              key: committedQuery.value.key || undefined,
              type: 1,
              sort: Number(committedQuery.value.sort || "1") as 1 | 2 | 3 | 4 | 5 | 6,
              tag_ids: committedQuery.value.tagId || undefined,
              page: nextPage,
              limit,
              page_mode: "count",
            });

      if (committedQuery.value.mode === "ai") {
        totalPages.value = 1;
        totalResults.value = payload.pagination.total ?? payload.list.length;
      } else {
        totalPages.value = Math.max(payload.pagination.total_pages ?? 1, 1);
        totalResults.value = Math.max(payload.pagination.total ?? 0, 0);
      }

      return {
        items: payload.list,
        hasMore:
          committedQuery.value.mode === "ai"
            ? false
            : nextPage < Math.max(payload.pagination.total_pages ?? 1, 1),
      };
    } catch (error) {
      requestError.value = error;
      totalPages.value = 1;
      totalResults.value = 0;
      console.warn(`[search-articles] request failed, using fallback: ${formatRequestError(error)}`);
      return {
        items: [],
        hasMore: false,
      };
    }
  },
});

// 用户搜索与文章搜索并行：输作者名时，读者既要他的文章，也可能想直接进主页。
// 这一栏是增强信息，读不到就不显示，不影响文章结果与错误态。
// 不 await（ADR-0016 约束 6）：首屏 setup 不能被第二个请求串行拖住。
const { data: userResults } = useAsyncData(
  () => `search-users:${committedQuery.value.mode}:${committedQuery.value.key.trim()}`,
  async (): Promise<PublicUserSearchItem[]> => {
    const keyword = committedQuery.value.key.trim();
    if (!keyword || committedQuery.value.mode === "ai") {
      return [];
    }
    try {
      const payload = await searchUsers({ key: keyword, limit: 6 });
      return payload.list;
    } catch {
      return [];
    }
  },
  { watch: [committedQuery] },
);

/**
 * 结果区页签：文章 / 用户。
 *
 * 以前「相关用户」是结果区上面单独一块卡片，文章结果又在下面另一个面板 ——
 * 一次搜索被切成两段，读者还得上下扫。现在并成同一区域的两个页签。
 *
 * 用户页签只在**真的有用户命中**时出现（AI 模式不查用户）：一个恒为 0 的页签
 * 只会让人多点一次。
 */
const activeTab = shallowRef<"article" | "user">("article");
const showUserTab = computed(() => (userResults.value?.length ?? 0) > 0);

// 换搜索词后用户栏空了 → 回到文章页签，否则会停在一个空页签上。
watch(showUserTab, (hasUsers) => {
  if (!hasUsers && activeTab.value === "user") {
    activeTab.value = "article";
  }
});

const sortOptions = [  { label: "综合相关度", value: "1" },  { label: "最新发布", value: "2" },
  { label: "回复最多", value: "3" },
  { label: "点赞最多", value: "4" },
  { label: "收藏最多", value: "5" },
  { label: "阅读最多", value: "6" },
];

watch(
  page,
  async (nextPage, previousPage) => {
    if (nextPage === previousPage) {
      return;
    }

    try {
      await searchPager.goToPage(nextPage);
    } catch {
      // 错误状态已在 fetchPage 中收集，这里不重复抛出。
    }
  },
  { flush: "post" },
);

const articles = computed(() => searchPager.currentItems.value);
const pending = computed(() => searchPager.pending.value);
const currentSearchPage = computed(() => searchPager.currentPage.value);
const hasPreviousPage = computed(() => searchPager.hasPreviousPage.value);
const hasNextPage = computed(() => searchPager.hasNextPage.value);
const isAiMode = computed(() => mode.value === "ai");
const hasActiveFilters = computed(
  () => Boolean(key.value.trim() || (!isAiMode.value && (tagId.value || sort.value !== "1"))),
);
const { prefersReducedMotion } = useMotionPreference();
const searchPlaceholder = computed(() =>
  isAiMode.value
    ? "用自然语言描述你想找的文章主题或问题…"
    : "输入关键字搜索文章标题、摘要或内容…",
);
const resultTitle = computed(() => (isAiMode.value ? "智能搜索结果" : "搜索结果"));
// 空态 / 错误态统一走纯函数（utils/searchState）：文案与"下一步该做什么"只写一处，
// 页面只负责把 actions 渲染成按钮。
const emptyState = computed(() =>
  resolveSearchEmptyState({
    mode: mode.value,
    key: committedQuery.value.key,
    tagId: committedQuery.value.tagId,
    pending: pending.value,
    failed: Boolean(requestError.value),
  }),
);
const emptyActions = computed(() => emptyState.value.actions);
const suggestionTags = computed(() => (tagOptions.value || []).slice(0, 6));

async function handleEmptyAction(action: SearchAction) {
  if (action === "retry") {
    try {
      await searchPager.refreshCurrentPage();
    } catch {
      // 失败状态已在 fetchPage 中收集，这里不重复抛出。
    }
    return;
  }
  if (action === "clear-filters") {
    handleReset();
    return;
  }
  if (action === "switch-mode") {
    handleToggleSearchMode();
    return;
  }
  await navigateTo("/");
}

function handleSuggestionTag(value: string) {
  tagId.value = value;
  key.value = "";
  handleSearch();
}

const showPager = computed(() => !isAiMode.value && (totalResults.value > 0 || currentSearchPage.value > 1));

function handleReset() {
  key.value = "";
  sort.value = "1";
  tagId.value = "";
  page.value = 1;
  router.push({
    path: "/search",
    query: isAiMode.value ? { mode: "ai" } : {},
  });
}

function handleSearch() {
  page.value = 1;
  router.push({
    path: "/search",
    query: buildQuery(1, mode.value),
  });
}

function buildQuery(targetPage = 1, targetMode: SearchMode = mode.value) {
  if (targetMode === "ai") {
    return {
      mode: "ai",
      ...(key.value.trim() ? { key: key.value.trim() } : {}),
    };
  }

  return {
    ...(key.value ? { key: key.value } : {}),
    ...(sort.value && sort.value !== "1" ? { sort: sort.value } : {}),
    ...(tagId.value ? { tag_ids: tagId.value } : {}),
    ...(targetPage > 1 ? { page: String(targetPage) } : {}),
  };
}

function handleSelectSearchMode(nextMode: SearchMode) {
  if (mode.value === nextMode) return;
  page.value = 1;
  if (nextMode === "ai") {
    sort.value = "1";
    tagId.value = "";
  }

  router.push({
    path: "/search",
    query: buildQuery(1, nextMode),
  });
}

function handleToggleSearchMode() {
  handleSelectSearchMode(isAiMode.value ? "normal" : "ai");
}

function scrollResultsIntoView() {
  if (typeof document === "undefined") return;
  const target = document.querySelector<HTMLElement>("[data-search-results]");
  if (!target) return;
  if (target.getBoundingClientRect().top < 0) {
    target.scrollIntoView({
      behavior: prefersReducedMotion.value ? "auto" : "smooth",
      block: "start",
    });
  }
}

function handlePageChange(nextPage: number) {
  const targetPage = Math.min(Math.max(nextPage, 1), Math.max(totalPages.value, 1));
  router.push({
    path: "/search",
    query: buildQuery(targetPage),
  });
  scrollResultsIntoView();
}

function isPrimaryEmptyAction(action: SearchAction, index: number): boolean {
  return index === 0 && (action === "retry" || action === "clear-filters");
}

watch(
  [currentSearchPage, totalPages, pending],
  async ([current, total, isPending]) => {
    if (isPending) {
      return;
    }

    const safeTotalPages = Math.max(total, 1);
    if (current <= safeTotalPages) {
      return;
    }

    await router.replace({
      path: "/search",
      query: buildQuery(safeTotalPages),
    });
  },
  { flush: "post" },
);
useNoIndexPage();
</script>

<template>
  <div class="page-stack">
    <section class="filter-card">
      <div class="search-head">
        <h1 class="section-title">搜索文章</h1>

        <div class="search-mode-switch" role="group" aria-label="搜索模式">
          <button
            type="button"
            class="search-mode-switch__btn"
            :class="{ 'is-active': !isAiMode }"
            :aria-pressed="!isAiMode"
            data-role="search-mode-normal"
            @click="handleSelectSearchMode('normal')"
          >
            关键词搜索
          </button>
          <button
            type="button"
            class="search-mode-switch__btn"
            :class="{ 'is-active': isAiMode }"
            :aria-pressed="isAiMode"
            data-role="search-mode-ai"
            @click="handleSelectSearchMode('ai')"
          >
            AI 语义搜索
          </button>
        </div>
      </div>

      <form role="search" class="space-y-4" @submit.prevent="handleSearch">
        <div class="search-bar">
          <NInput
            v-model:value="key"
            class="search-field search-bar__input"
            name="article-search"
            autocomplete="off"
            aria-label="搜索文章关键字"
            clearable
            :placeholder="searchPlaceholder"
          />
          <NButton type="primary" attr-type="submit" class="search-bar__submit">搜索</NButton>
        </div>

        <div
          class="search-filters-track"
          :class="{ 'is-collapsed': isAiMode }"
          :inert="isAiMode ? true : undefined"
        >
          <div class="search-filters-clip">
            <div class="search-filters-row">
              <div class="flex items-center">
                <!-- 标签菜单与"发布文章"里那个 chip 网格是同一个组件：
                     竖向列表翻着找标签是发布流程里的老痛点，搜索页同理。 -->
                <ChipSelect
                  v-model="tagModel"
                  :options="tagChipOptions"
                  placeholder="全部标签"
                  data-role="search-tag"
                />
              </div>

              <label class="flex items-center">
                <span class="sr-only">排序方式</span>
                <select
                  v-model="sort"
                  name="sort"
                  class="search-select"
                  aria-label="排序方式"
                  @change="handleSearch"
                >
                  <option v-for="option in sortOptions" :key="option.value" :value="option.value">
                    {{ option.label }}
                  </option>
                </select>
              </label>

              <button
                v-if="hasActiveFilters"
                type="button"
                class="search-reset-btn"
                @click="handleReset"
              >
                重置筛选
              </button>
            </div>
          </div>
        </div>
      </form>
    </section>

    <section class="blueprint-panel" data-search-results>
      <div class="mb-5 flex flex-wrap items-baseline justify-between gap-3">
        <h2 class="section-title">{{ resultTitle }}</h2>
        <div class="text-sm text-ink-muted tabular-nums" aria-live="polite">
          <template v-if="isAiMode">共 {{ totalResults }} 条结果</template>
          <template v-else>
            共 {{ totalResults }} 条结果 · 第 {{ currentSearchPage }} / {{ Math.max(totalPages, 1) }} 页
          </template>
        </div>
      </div>

      <!-- 结果分类：文章 / 用户。
           以前「相关用户」是结果区上面单独一块，「文章」又在下面另一个面板里——
           两段式卡片把一页切碎，读者还得上下扫。现在并成同一区域的两个 tab。 -->
      <div v-if="showUserTab" class="search-result-tabs" role="tablist" aria-label="搜索结果分类">
        <button
          type="button"
          role="tab"
          class="search-result-tab"
          :class="{ 'search-result-tab--active': activeTab === 'article' }"
          :aria-selected="activeTab === 'article'"
          data-role="search-tab-article"
          @click="activeTab = 'article'">
          文章<span class="search-result-tab__count">{{ totalResults }}</span>
        </button>
        <button
          type="button"
          role="tab"
          class="search-result-tab"
          :class="{ 'search-result-tab--active': activeTab === 'user' }"
          :aria-selected="activeTab === 'user'"
          data-role="search-tab-user"
          @click="activeTab = 'user'">
          用户<span class="search-result-tab__count">{{ userResults?.length ?? 0 }}</span>
        </button>
      </div>

      <!-- 用户页签：只列账号，点进去是主页。 -->
      <div v-if="activeTab === 'user'" class="search-user-list" role="tabpanel">
        <NuxtLink
          v-for="user in userResults || []"
          :key="user.id"
          :to="`/users/${user.id}`"
          class="search-user-card"
        >
          <img
            v-if="user.avatar"
            :src="user.avatar"
            alt=""
            class="search-user-card__avatar"
            loading="lazy"
          >
          <span v-else class="search-user-card__avatar search-user-card__avatar--fallback" aria-hidden="true">
            {{ user.nickname.slice(0, 1) }}
          </span>
          <span class="search-user-card__text">
            <span class="search-user-card__name">{{ user.nickname }}</span>
            <span class="search-user-card__abstract">{{ user.abstract || "还没有写简介" }}</span>
          </span>
        </NuxtLink>
      </div>

      <template v-else>
      <!-- 结果区骨架优先：搜索/标签请求并行跑，结果未到时先出结构占位（不是「加载中…」文案）。 -->
      <div v-if="pending && !articles.length" class="space-y-4">
        <LoadingSkeleton :rows="3" variant="card" label="搜索结果正在加载" />
      </div>
      <div
        v-else-if="articles.length"
        class="search-results-list space-y-4"
        :class="{ 'is-updating': pending }"
      >
        <ArticleFeedItem
          v-for="article in articles"
          :key="article.id"
          :article="article"
          variant="search"
        />
      </div>

      <ProfileEmptyState
        v-else
        size="lg"
        :pending="pending"
        :title="emptyState.title"
        :description="emptyState.description"
        :hints="emptyState.hints"
      >
        <button
          v-for="(action, index) in emptyActions"
          :key="action"
          type="button"
          class="search-empty-action"
          :class="{ 'search-empty-action--primary': isPrimaryEmptyAction(action, index) }"
          @click="handleEmptyAction(action)"
        >
          {{ SEARCH_ACTION_LABELS[action] }}
        </button>
      </ProfileEmptyState>

      <div v-if="suggestionTags.length && emptyState.kind === 'idle'" class="mt-5 border-t border-line-faint pt-4">
        <p class="text-sm text-ink-muted">从标签开始浏览：</p>
        <div class="mt-3 flex flex-wrap gap-2">
          <button
            v-for="tag in suggestionTags"
            :key="tag.value"
            type="button"
            class="search-suggestion-chip"
            @click="handleSuggestionTag(String(tag.value))"
          >
            {{ tag.label }}
          </button>
        </div>
      </div>

      <div v-if="showPager" class="mt-6 flex flex-wrap items-center justify-end gap-3 border-t border-line-faint pt-5 text-sm text-ink-muted">
        <div class="flex items-center gap-3 blueprint-actions">
          <NButton quaternary :disabled="!hasPreviousPage" attr-type="button" @click="handlePageChange(currentSearchPage - 1)">
            上一页
          </NButton>
          <NButton
            type="primary"
            ghost
            :disabled="!hasNextPage || currentSearchPage >= totalPages"
            :loading="pending"
            attr-type="button"
            @click="handlePageChange(currentSearchPage + 1)"
          >
            下一页
          </NButton>
        </div>
      </div>
      </template>
    </section>
  </div>
</template>

<style scoped>
.search-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1rem;
  margin-bottom: 1.25rem;
}

.search-mode-switch {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.25rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  background: var(--color-bg-subtle);
}

.search-mode-switch__btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.25rem;
  padding: 0 0.875rem;
  border: 0;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.search-mode-switch__btn.is-active {
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-weight: 600;
}

.search-mode-switch__btn:active {
  transform: scale(0.97);
}

.search-mode-switch__btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.search-bar {
  display: flex;
  align-items: stretch;
  gap: 0.75rem;
}

.search-bar__input {
  flex: 1 1 auto;
  min-width: 0;
}

.search-bar__submit {
  flex: 0 0 auto;
  min-width: 5.5rem;
  min-height: 2.75rem;
}

/* 普通 ↔ AI 模式切换：筛选栏平滑收展，避免下方结果区零帧跳变。 */
.search-filters-track {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows var(--motion-base) var(--motion-ease);
}

.search-filters-track.is-collapsed {
  grid-template-rows: 0fr;
  transition: grid-template-rows var(--motion-fast) var(--motion-ease);
}

.search-filters-clip {
  overflow: hidden;
  min-height: 0;
  opacity: 1;
  transition: opacity var(--motion-fast) var(--motion-ease);
}

.search-filters-track.is-collapsed .search-filters-clip {
  opacity: 0;
}

.search-filters-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  gap: 0.75rem 1rem;
  align-items: center;
  padding-top: 0.25rem;
}

.search-reset-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.75rem;
  padding: 0 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  white-space: nowrap;
  cursor: pointer;
  transition:
    border-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.search-reset-btn:active {
  transform: scale(0.97);
}

.search-reset-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.search-results-list {
  opacity: 1;
  transition: opacity var(--motion-fast) var(--motion-ease);
}

.search-results-list.is-updating {
  opacity: 0.35;
}

.search-empty-action,
.search-suggestion-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.75rem;
  padding: 0 1rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  background: var(--color-surface);
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  transition:
    border-color var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.search-empty-action--primary {
  border-color: var(--color-ink);
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-weight: 600;
}

.search-empty-action:active,
.search-suggestion-chip:active {
  transform: scale(0.97);
}

.search-empty-action:focus-visible,
.search-suggestion-chip:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

@media (hover: hover) and (pointer: fine) {
  .search-mode-switch__btn:not(.is-active):hover {
    color: var(--color-ink);
  }

  .search-reset-btn:hover {
    border-color: var(--color-line-strong);
    background: var(--color-hover-surface);
    color: var(--color-ink);
  }

  .search-empty-action:not(.search-empty-action--primary):hover,
  .search-suggestion-chip:hover {
    border-color: var(--color-line-strong);
    background: var(--color-hover-surface);
  }

  .search-empty-action--primary:hover {
    opacity: 0.9;
  }
}

@media (max-width: 768px) {
  .search-bar {
    flex-direction: column;
  }

  .search-filters-row {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (prefers-reduced-motion: reduce) {
  .search-mode-switch__btn,
  .search-filters-track,
  .search-filters-track.is-collapsed,
  .search-filters-clip,
  .search-reset-btn,
  .search-results-list,
  .search-empty-action,
  .search-suggestion-chip {
    transition: none;
  }

  .search-mode-switch__btn:active,
  .search-reset-btn:active,
  .search-empty-action:active,
  .search-suggestion-chip:active {
    transform: none;
  }
}
</style>
