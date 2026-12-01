<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { NButton, NInput, NPagination, useMessage } from "naive-ui";
import ChipSelect from "~/components/common/ChipSelect.vue";
import LoadingSkeleton from "~/components/common/LoadingSkeleton.vue";
import StudioArticleRow from "~/components/studio/StudioArticleRow.vue";
import { deleteOwnArticle } from "~/services/article";
import { getTagOptions } from "~/services/search";
import { errorMessage } from "~/utils/errorMessage";

definePageMeta({
  layout: "studio",
  middleware: "auth",
});

type ArticleStatusFilter = 0 | 1 | 2 | 3 | 4;

const route = useRoute();
const router = useRouter();
const message = useMessage();
const { openWriteEntry } = useWriteEntry();
// 站点发布开关关闭时，这里也不出现「创作文章」入口（与页头同一份判定）。
const { entryVisible } = useArticleWritePolicy();

const key = shallowRef("");
const sort = shallowRef("2");
const tagId = shallowRef("");
const page = shallowRef(1);
const statusFilter = shallowRef<ArticleStatusFilter>(0);

const sortOptions = [
  { label: "最新发布", value: "2" },
  { label: "综合相关度", value: "1" },
  { label: "回复最多", value: "3" },
  { label: "点赞最多", value: "4" },
  { label: "收藏最多", value: "5" },
  { label: "阅读最多", value: "6" },
] as const;

const statusOptions = [
  { label: "全部状态", value: 0 },
  { label: "草稿", value: 1 },
  { label: "待审核", value: 2 },
  { label: "已发布", value: 3 },
  { label: "已拒绝", value: 4 },
] as const;

watch(
  () => route.query,
  (query) => {
    key.value = typeof query.key === "string" ? query.key : "";
    sort.value = typeof query.sort === "string" ? query.sort : "2";
    tagId.value = typeof query.tag_ids === "string" ? query.tag_ids : "";
    page.value = typeof query.page === "string" && query.page ? Math.max(Number(query.page) || 1, 1) : 1;
    statusFilter.value =
      typeof query.status === "string" && ["1", "2", "3", "4"].includes(query.status)
        ? (Number(query.status) as ArticleStatusFilter)
        : 0;
  },
  { immediate: true },
);

const { data: tagOptions } = await useAsyncData("studio-profile-tag-options", () => getTagOptions().catch(() => []));
const articleListRef = ref<HTMLElement | null>(null);

const tagChipOptions = computed(() =>
  (tagOptions.value ?? []).map((option) => ({ label: option.label, value: String(option.value) })),
);

const tagModel = computed<string | null>({
  get: () => tagId.value || null,
  set: (value) => {
    const next = typeof value === "string" ? value : "";
    if (next === tagId.value) return;
    tagId.value = next;
    handleSearch();
  },
});

const articleQuery = computed(() => ({
  type: 4 as const,
  key: key.value.trim() || undefined,
  tag_ids: tagId.value || undefined,
  sort: Number(sort.value || "2") as 1 | 2 | 3 | 4 | 5 | 6,
  status: statusFilter.value || undefined,
  page: page.value,
  limit: 9,
  page_mode: "count" as const,
  auth: true,
}));

const {
  articles,
  pending,
  pagination,
  total,
  refresh,
  requestError,
} = await useArticleSearch(articleQuery, {
  key: computed(
    () =>
      `studio-profile-search:${JSON.stringify({
        key: key.value.trim(),
        sort: sort.value,
        tag_ids: tagId.value,
        status: statusFilter.value,
        page: page.value,
      })}`,
  ),
  server: false,
  lazy: true,
});

const totalPages = computed(() => Math.max(pagination.value.total_pages || 0, 1));

watch(
  () => pagination.value.total_pages,
  (nextTotalPages) => {
    if (nextTotalPages && page.value > nextTotalPages) {
      handlePageChange(nextTotalPages);
    }
  },
);

function buildQuery(targetPage = 1) {
  return {
    ...(key.value.trim() ? { key: key.value.trim() } : {}),
    ...(sort.value !== "2" ? { sort: sort.value } : {}),
    ...(tagId.value ? { tag_ids: tagId.value } : {}),
    ...(statusFilter.value ? { status: String(statusFilter.value) } : {}),
    ...(targetPage > 1 ? { page: String(targetPage) } : {}),
  };
}

function applyFilters(targetPage = 1) {
  void router.push({
    path: "/studio/profile",
    query: buildQuery(targetPage),
  });
}

function handleReset() {
  key.value = "";
  sort.value = "2";
  tagId.value = "";
  statusFilter.value = 0;
  page.value = 1;
  applyFilters(1);
}

function handleSearch() {
  page.value = 1;
  applyFilters(1);
}

function handlePageChange(nextPage: number) {
  page.value = nextPage;
  applyFilters(nextPage);
  if (import.meta.client) {
    const prefersReducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    articleListRef.value?.scrollIntoView({
      behavior: prefersReducedMotion ? "auto" : "smooth",
      block: "start",
    });
  }
}

function statusLabel(status: number) {
  return statusOptions.find((item) => item.value === status)?.label ?? `状态 ${status}`;
}

function statusType(status: number): "default" | "success" | "warning" | "error" {
  if (status === 3) return "success";
  if (status === 2) return "warning";
  if (status === 4) return "error";
  return "default";
}

/**
 * 卡片上唯一的"异常状态"标签：可见性异常优先，其次"评论已关闭"。
 *
 * 名字如实说明它可能返回两类东西 —— 之前叫 visibilityLabel 却会返回
 * "评论已关闭"，读代码的人会以为只有可见性。
 */
function articleStateLabel(item: { visibility_status?: string; comments_toggle?: boolean }) {
  if (item.visibility_status && item.visibility_status !== "visible") {
    if (item.visibility_status === "user_hidden") return "仅自己可见";
    if (item.visibility_status === "admin_hidden") return "管理员隐藏";
    return item.visibility_status;
  }
  return item.comments_toggle === false ? "评论已关闭" : "";
}

/** 打开编辑器：与原先同一个入口（新标签页的写文章页，带 article_id）。 */
function openEditor(id: string) {
  openWriteEntry({ articleId: id });
}

async function handleDelete(id: string) {
  try {
    await deleteOwnArticle(id);
    message.success("文章已删除");
    await refresh();

    if (!articles.value.length && page.value > 1) {
      handlePageChange(page.value - 1);
    }
  } catch (error) {
    message.error(errorMessage(error, "删除文章失败"));
  }
}

useSeoMeta({
  title: "个人中心 - 我的文章",
});
useNoIndexPage();
</script>

<template>
  <div class="page-stack">
    <section class="surface-card p-5 md:p-6">
      <div class="mb-5 flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 class="section-title">我的文章</h1>
        </div>
        <div class="flex flex-wrap items-center gap-3">
          <NuxtLink
            v-if="entryVisible"
            to="/studio/write"
            target="_blank"
            rel="noopener noreferrer"
            class="glass-badge"
            @click.prevent="openWriteEntry()">创作文章</NuxtLink>
          <NButton quaternary @click="refresh()">刷新列表</NButton>
          <div class="text-sm muted tabular-nums">共 {{ total }} 篇，当前第 {{ pagination.page }} / {{ totalPages }} 页</div>
        </div>
      </div>

      <form class="space-y-4" role="search" @submit.prevent="handleSearch">
        <NInput
          v-model:value="key"
          name="my-article-keyword"
          autocomplete="off"
          round
          clearable
          placeholder="按标题、摘要或正文关键字筛选我的文章…"
          @keydown.enter.prevent="handleSearch"
        />

        <div class="grid gap-4 xl:grid-cols-4 md:grid-cols-2">
          <label class="flex items-center">
            <select
              v-model="statusFilter"
              name="status"
              aria-label="文章状态"
              class="h-12 w-full rounded-field border border-line bg-surface px-4 text-sm text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink"
              @change="handleSearch"
            >
              <option v-for="option in statusOptions" :key="option.value" :value="option.value">
                {{ option.label }}
              </option>
            </select>
          </label>

          <div class="flex items-center">
            <ChipSelect
              v-model="tagModel"
              :options="tagChipOptions"
              placeholder="全部标签"
              data-role="studio-profile-tag"
            />
          </div>

          <label class="flex items-center">
            <select
              v-model="sort"
              name="sort"
              aria-label="排序方式"
              class="h-12 w-full rounded-field border border-line bg-surface px-4 text-sm text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink"
              @change="handleSearch"
            >
              <option v-for="option in sortOptions" :key="option.value" :value="option.value">
                {{ option.label }}
              </option>
            </select>
          </label>

          <div class="flex items-center justify-end gap-3">
            <NButton quaternary @click="handleReset">重置</NButton>
            <NButton type="primary" attr-type="submit">查询</NButton>
          </div>
        </div>
      </form>
    </section>

    <section ref="articleListRef" class="surface-card p-5 md:p-6">
      <!-- 票 351：列表项压成一层卡片。封面固定 160×90 在左，右侧一列是
           标题 / 摘要两行 / 标签 / 底部一行；底部左边状态与操作、右边四个计数。 -->
      <div v-if="pending && !articles.length" class="space-y-4">
        <LoadingSkeleton :rows="3" variant="card" label="我的文章正在加载" />
      </div>

      <div v-else-if="articles.length" class="studio-article-list">
        <StudioArticleRow
          v-for="item in articles"
          :key="item.id"
          :article="item"
          :status-label="statusLabel(item.publish_status)"
          :status-type="statusType(item.publish_status)"
          :visibility-label="articleStateLabel(item)"
          @delete="handleDelete"
          @edit="openEditor" />
      </div>

      <StudioEmptyState
        v-else
        title="当前筛选下没有文章"
        :description="
          requestError
            ? '文章列表暂时加载失败，请刷新页面或稍后再试。'
            : '可以调整关键词、标签、状态或排序方式后再试。'
        "
      />

      <div
        v-if="total > 0"
        class="mt-6 flex flex-wrap items-center justify-between gap-4 border-t border-line pt-5"
      >
        <NPagination
          :page="pagination.page"
          :page-count="totalPages"
          :page-slot="7"
          @update:page="handlePageChange"
        />
      </div>
    </section>
  </div>
</template>
