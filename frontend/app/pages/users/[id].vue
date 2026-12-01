<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from "vue";
import { NButton, NInput, NSelect, useMessage } from "naive-ui";
import ArticleFeedItem from "~/components/article/ArticleFeedItem.vue";
import LoadingSkeleton from "~/components/common/LoadingSkeleton.vue";
import ProfileCategoryExplorer from "~/components/profile/ProfileCategoryExplorer.vue";
import ProfileCollectionShelf from "~/components/profile/ProfileCollectionShelf.vue";
import ProfileEmptyState from "~/components/profile/ProfileEmptyState.vue";
import ProfileHeroCard from "~/components/profile/ProfileHeroCard.vue";
import ProfileRelationList from "~/components/profile/ProfileRelationList.vue";
import { getProfileCategories } from "~/services/category";
import { getPublicFavoriteFolders, getOwnFavoriteFolders, getFavoriteFolderArticles } from "~/services/favorite";
import { getRelations, followUser, unfollowUser } from "~/services/follow";
import { searchArticles } from "~/services/search";
import { readListPayload } from "~/services/listData";
import { useDraftChatJump } from "~/composables/useDraftChatJump";
import { useMotionPreference } from "~/composables/useMotionPreference";
import { getSelfUserDetail, getUserBaseInfo } from "~/services/user";
import { formatCount } from "~/utils/format";
import { getAuthorButtonLabel, isFollowing } from "~/utils/relation";
import { errorMessage } from "~/utils/errorMessage";
import type { SearchArticleItem } from "~/types/api";

type UserTab = "articles" | "favorites" | "categories" | "follow" | "fans";
const USER_TABS: UserTab[] = ["articles", "favorites", "categories", "follow", "fans"];

function resolveUserTab(value: unknown): UserTab {
  return typeof value === "string" && USER_TABS.includes(value as UserTab) ? (value as UserTab) : "articles";
}

const route = useRoute();
const router = useRouter();
const authStore = useAuthStore();
const uiStore = useUiStore();
const { jumpToDraftChat } = useDraftChatJump();
const profileDrawerToggleRef = ref<HTMLInputElement | null>(null);

function handleProfileDrawerKeydown(event: KeyboardEvent) {
  if (event.key === "Escape" && profileDrawerToggleRef.value?.checked) {
    profileDrawerToggleRef.value.checked = false;
  }
}

onMounted(() => {
  window.addEventListener("keydown", handleProfileDrawerKeydown);
});

onBeforeUnmount(() => {
  window.removeEventListener("keydown", handleProfileDrawerKeydown);
});
const { prefersReducedMotion } = useMotionPreference();
const message = useMessage();
const userId = computed(() => route.params.id as string);
const profileLoadFailed = shallowRef(false);

const activeTab = computed<UserTab>(() => resolveUserTab(route.query.tab));

function updateActiveTab(value: UserTab) {
  void router.replace({
    query: {
      ...route.query,
      ...(value === "articles" ? { tab: undefined } : { tab: value }),
    },
  });
}

const favoriteFolderId = computed<string>({
  get: () => (typeof route.query.folder === "string" ? route.query.folder : ""),
  set: (value) => {
    void router.replace({
      query: {
        ...route.query,
        ...(value ? { folder: value } : { folder: undefined }),
      },
    });
  },
});

const { data: profile, pending: profilePending, refresh: refreshProfile } = useAsyncData(
  () => `user-base-${userId.value}`,
  () =>
    getUserBaseInfo(userId.value)
      .then((data) => {
        profileLoadFailed.value = false;
        return data;
      })
      .catch(() => {
        profileLoadFailed.value = true;
        return {
          id: userId.value,
          code_age: 0,
          avatar: "",
          nickname: "未知作者",
          abstract: "",
          view_count: 0,
          article_visited_count: 0,
          article_count: 0,
          fans_count: 0,
          follow_count: 0,
          favor_count: 0,
          digg_count: 0,
          comment_count: 0,
          favorites_visibility: true,
          followers_visibility: true,
          fans_visibility: true,
          relation: 0,
          place: "",
        };
      }),
  {
    watch: [userId],
    server: false,
    lazy: true,
  },
);

const isSelf = computed(() => authStore.profileId != null && String(authStore.profileId) === profile.value?.id);
const relationText = computed(() => getAuthorButtonLabel(profile.value?.relation));

const { data: selfDetail } = useAsyncData(
  () => `self-detail:${authStore.profileId || "guest"}:${isSelf.value ? "self" : "other"}`,
  () => (isSelf.value ? getSelfUserDetail() : Promise.resolve(null)),
  {
    watch: [computed(() => authStore.profileId), isSelf],
  },
);

const profileAbstractText = computed(() => {
  if (isSelf.value) {
    return selfDetail.value?.abstract || "";
  }
  return profile.value?.abstract || "";
});

/**
 * 文章流：分页 + 仅在本作者范围内搜索。
 *
 * 2026-11-12 补：之前只有第一页 12 条，没有分页，也没有搜索 —— 作者有 205 篇时
 * 读者只能看到最新 12 篇。搜索沿用同一个端点（`type=3` 已经按 `author_id` 过滤），
 * 加 `key` 即可；关键词与页码都进 params，`useArticleSearch` 会按指纹重新取数。
 */
const articlePage = ref(1);
const articleKeyword = ref("");
const articleKeywordDraft = ref("");

const articleQuery = computed(() => ({
  type: 3 as const,
  author_id: userId.value,
  page: articlePage.value,
  limit: 12,
  page_mode: "count" as const,
  sort: 2 as const,
  ...(articleKeyword.value ? { key: articleKeyword.value } : {}),
}));

// 文章流与下面几个源一起在 setup 里**并行发起**（ADR-0016 约束 6：不得串行 await）：
// `useArticleSearch` 内部已经开始取数，这里只把它的句柄等回来，不阻塞 setup。
const articleSearchPromise = useArticleSearch(articleQuery, {
  key: computed(() => `user-articles:${userId.value}`),
  server: false,
  lazy: true,
});
type UserArticlesState = Awaited<ReturnType<typeof useArticleSearch>>;
const articleSearch = shallowRef<UserArticlesState | null>(null);
void articleSearchPromise
  .then((state) => {
    articleSearch.value = state;
  })
  .catch(() => undefined);
const articles = computed(() => articleSearch.value?.articles.value ?? []);
const articlePending = computed(() => articleSearch.value?.pending.value ?? true);
const articleTotal = computed(() => articleSearch.value?.pagination.value?.total ?? 0);
const articleTotalPages = computed(() => {
  const totalPages = articleSearch.value?.pagination.value?.total_pages ?? 0;
  if (totalPages > 0) return totalPages;
  // 后端只给 has_more 时用"当前页 + 1"兜底，至少让"下一页"可用。
  return articleSearch.value?.pagination.value?.has_more ? articlePage.value + 1 : articlePage.value;
});

/** 页码下拉的选项：1..总页数，标签直接写"第 N 页"。 */
const articlePageOptions = computed(() =>
  Array.from({ length: Math.max(articleTotalPages.value, 1) }, (_, index) => ({
    label: `第 ${index + 1} 页`,
    value: index + 1,
  })),
);

const articleListRef = ref<HTMLElement | null>(null);

function applyArticleSearch() {
  articleKeyword.value = articleKeywordDraft.value.trim();
  articlePage.value = 1;
}

function clearArticleSearch() {
  articleKeywordDraft.value = "";
  articleKeyword.value = "";
  articlePage.value = 1;
}

async function goArticlePage(page: number) {
  const next = Math.min(Math.max(1, page), articleTotalPages.value);
  if (next === articlePage.value) return;
  articlePage.value = next;
  await nextTick();
  articleListRef.value?.scrollIntoView({ behavior: prefersReducedMotion.value ? "auto" : "smooth", block: "start" });
}

const favoriteLocked = computed(() => !isSelf.value && profile.value?.favorites_visibility === false);
const followLocked = computed(() => !authStore.isLoggedIn || (!isSelf.value && profile.value?.followers_visibility === false));
const fansLocked = computed(() => !authStore.isLoggedIn || (!isSelf.value && profile.value?.fans_visibility === false));

const { data: favoriteFolders, pending: favoriteFoldersPending } = useAsyncData(
  () => `user-favorite-folders:${userId.value}:${isSelf.value ? "self" : "public"}:${favoriteLocked.value ? "locked" : "open"}`,
  async () => {
    if (favoriteLocked.value) {
      return { list: [], count: 0 };
    }

    return isSelf.value ? getOwnFavoriteFolders() : getPublicFavoriteFolders(userId.value);
  },
  {
    watch: [userId, isSelf, favoriteLocked],
  },
);

watch(
  () => [favoriteFolders.value?.list, favoriteFolderId.value] as const,
  ([list, current]) => {
    if (!list?.length) {
      if (current) {
        favoriteFolderId.value = "";
      }
      return;
    }

    if (!current || !list.some((item) => item.id === current)) {
      favoriteFolderId.value = list[0]?.id ?? "";
    }
  },
  { immediate: true },
);

const { data: favoriteArticles, pending: favoriteArticlesPending, error: favoriteArticlesError } = useAsyncData(
  () => `user-favorite-articles:${favoriteFolderId.value || "empty"}:${favoriteLocked.value ? "locked" : "open"}`,
  async () => {
    if (favoriteLocked.value || !favoriteFolderId.value) {
      return { list: [], count: 0 };
    }

    return getFavoriteFolderArticles({
      favoriteId: favoriteFolderId.value,
      page: 1,
      limit: 18,
      // 看自己的主页要带 token：非默认收藏夹对匿名读面是 403（后端只会放行
      // 默认夹），不带 token 就会被吞成"这个收藏夹还是空的"——本人看自己
      // 的夹子却看不到内容（2026-11-12 修）。看别人的主页仍然匿名读，
      // 后端只列已发布文章（票 344 的口径不变）。
      auth: isSelf.value,
    });
  },
  {
    watch: [favoriteFolderId, favoriteLocked],
  },
);

const { data: followData, pending: followPending, refresh: refreshFollowData } = useAsyncData(
  () => `user-follow:${userId.value}:${authStore.profileId || "guest"}:${followLocked.value ? "locked" : "open"}`,
  async () => {
    if (followLocked.value) {
      return { list: [], has_more: false };
    }

    return getRelations({
      type: "follow",
      userId: userId.value,
      page: 1,
      limit: 30,
    });
  },
  {
    watch: [userId, computed(() => authStore.profileId), followLocked],
  },
);

const { data: fansData, pending: fansPending, refresh: refreshFansData } = useAsyncData(
  () => `user-fans:${userId.value}:${authStore.profileId || "guest"}:${fansLocked.value ? "locked" : "open"}`,
  async () => {
    if (fansLocked.value) {
      return { list: [], has_more: false };
    }

    return getRelations({
      type: "fans",
      userId: userId.value,
      page: 1,
      limit: 30,
    });
  },
  {
    watch: [userId, computed(() => authStore.profileId), fansLocked],
  },
);

// ── 分类栏（票 321）：只读。分类列表公开可读，点分类再按 author_id + category_id 取文章 ──
// 分类的写操作不在这一页（票 327 口径）：公开主页对任何身份都只读，新建 / 改名 / 删除
// 只在个人中心 `/studio/categories`。这里只留取数与就地展开。
const categoriesLoadFailed = shallowRef(false);

const { data: categoriesData, pending: categoriesPending } = useAsyncData(
  () => `user-categories:${userId.value}`,
  () =>
    getProfileCategories(userId.value)
      .then((data) => {
        categoriesLoadFailed.value = false;
        return data;
      })
      .catch(() => {
        // 读不到分类不能连累整页：退回空列表，由 failed 标记让分类栏说明原因。
        categoriesLoadFailed.value = true;
        return { list: [], count: 0 };
      }),
  {
    watch: [userId],
    server: false,
    lazy: true,
  },
);

const categories = computed(() => categoriesData.value?.list ?? []);

const activeCategoryId = shallowRef("");
const categoryArticles = shallowRef<SearchArticleItem[]>([]);
const categoryArticlesPending = shallowRef(false);
const categoryArticlesFailed = shallowRef(false);

/** 就地展开：点一个分类 → 取该作者该分类下的公开文章，不跳页。 */
async function loadCategoryArticles(categoryId: string) {
  const targetUser = userId.value;
  categoryArticlesPending.value = true;
  categoryArticlesFailed.value = false;

  try {
    const payload = await searchArticles({
      type: 3,
      author_id: targetUser,
      category_id: categoryId,
      page: 1,
      limit: 12,
      page_mode: "count",
      sort: 2,
    });

    // 请求返回时用户可能已经换分类 / 换主页：丢弃过期结果，别把旧分类的文章画上去。
    if (activeCategoryId.value !== categoryId || userId.value !== targetUser) return;

    categoryArticles.value = readListPayload(payload).list;
  } catch {
    if (activeCategoryId.value !== categoryId || userId.value !== targetUser) return;

    categoryArticles.value = [];
    categoryArticlesFailed.value = true;
  } finally {
    if (activeCategoryId.value === categoryId && userId.value === targetUser) {
      categoryArticlesPending.value = false;
    }
  }
}

watch(activeCategoryId, (categoryId) => {
  categoryArticles.value = [];
  categoryArticlesFailed.value = false;

  if (!categoryId) {
    categoryArticlesPending.value = false;
    return;
  }

  void loadCategoryArticles(categoryId);
});

// 换一个人看主页时收起已展开的分类，避免把上一位作者的文章留在栏里。
watch(userId, () => {
  activeCategoryId.value = "";
});

// ── 分类栏的写操作已移出本页（票 327）：公开主页对任何身份都只读 ──
//
// 新建 / 改名 / 删除连同二次确认全在个人中心 `/studio/categories`
// （`useProfileCategoryManage` + `ProfileCategoryFormModal` 只在那里用）。
// 本页保留展示链路：分类列表、文章数、点分类就地展开、空态与失败态。

// 公开主页不再播报"公开收藏夹 N 个 / N 关注 / N 粉丝"：右侧成就卡已经给了关注与
// 粉丝的数字，收藏夹的数量对访客没有决策价值（2026-11-12 按需求去掉整块）。

const visibilityBadges = computed(() => [
  profile.value?.favorites_visibility ? "收藏公开" : "收藏私密",
  profile.value?.followers_visibility ? "关注公开" : "关注私密",
  profile.value?.fans_visibility ? "粉丝公开" : "粉丝私密",
]);

const followActionPending = ref(false);

const USER_TAB_ITEMS: { label: string; value: UserTab }[] = [
  { label: "文章", value: "articles" },
  { label: "收藏", value: "favorites" },
  { label: "分类", value: "categories" },
  { label: "关注", value: "follow" },
  { label: "粉丝", value: "fans" },
];

function handleTabKeydown(event: KeyboardEvent, index: number) {
  let nextIndex = -1;
  if (event.key === "ArrowRight") nextIndex = (index + 1) % USER_TAB_ITEMS.length;
  else if (event.key === "ArrowLeft") nextIndex = (index - 1 + USER_TAB_ITEMS.length) % USER_TAB_ITEMS.length;
  else if (event.key === "Home") nextIndex = 0;
  else if (event.key === "End") nextIndex = USER_TAB_ITEMS.length - 1;
  if (nextIndex < 0) return;
  event.preventDefault();
  const nextTab = USER_TAB_ITEMS[nextIndex];
  if (!nextTab) return;
  updateActiveTab(nextTab.value);
  const tablist = (event.currentTarget as HTMLElement | null)?.parentElement;
  const target = tablist?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[nextIndex];
  target?.focus();
}

async function handleFollow() {
  if (!profile.value || followActionPending.value) return;
  if (profileLoadFailed.value) {
    message.error("作者资料加载失败，当前无法执行关注操作");
    return;
  }
  const isLoggedIn = await authStore.initializeSession();
  if (!isLoggedIn) {
    uiStore.openAuthModal();
    return;
  }

  followActionPending.value = true;
  try {
    if (isFollowing(profile.value.relation)) {
      await unfollowUser(profile.value.id);
      message.success("已取消关注");
    } else {
      await followUser(profile.value.id);
      message.success("已关注作者");
    }
    await Promise.all([refreshProfile(), refreshFollowData(), refreshFansData()]);
  } catch (error) {
    message.error(errorMessage(error, "操作失败"));
  } finally {
    followActionPending.value = false;
  }
}

async function handlePrivateMessage() {
  if (!profile.value) return;
  if (profileLoadFailed.value) {
    message.error("作者资料加载失败，当前无法发起私信");
    return;
  }
  const isLoggedIn = await authStore.initializeSession();
  if (!isLoggedIn) {
    uiStore.openAuthModal();
    return;
  }

  // 四个 draft_* 参数由 useDraftChatJump / buildDraftChatQuery 单一来源生成，
  // 与文章页共用同一份跨页契约（票 265）。
  void jumpToDraftChat({
    receiverId: profile.value.id,
    receiverNickname: profile.value.nickname || "新会话",
    receiverAvatar: profile.value.avatar || "",
    relation: profile.value.relation ?? 0,
  });
}

// 公开主页的关注 / 粉丝列表只展示，不提供取消关注或回关：
// 那是"管理我的关系"的动作，属于个人中心，不该出现在别人的主页上。

useSeoMeta({
  title: computed(() => `${profile.value?.nickname || "作者"} - 个人主页`),
  description: computed(() => profile.value?.abstract || "开发者个人主页"),
});
</script>

<template>
  <div class="page-stack">
    <div class="content-grid">
      <div class="page-stack">
        <!-- 骨架优先（ADR-0016 约束 6）：所有源并行发起、setup 不等待；资料未到时先占位。 -->
        <ProfileHeroCard
          v-if="profile"
          :profile="profile"
          :abstract-text="profileAbstractText"
          :is-self="isSelf"
          :relation-text="relationText"
          :action-disabled="profileLoadFailed"
          :action-active="isFollowing(profile?.relation)"
          :follow-loading="followActionPending"
          @follow="handleFollow"
          @message="handlePrivateMessage"
          @select-tab="updateActiveTab($event)"
        />
        <LoadingSkeleton
          v-else-if="profilePending"
          :rows="3"
          variant="card"
          label="作者主页正在加载"
        />

        <section class="blueprint-panel">
          <div v-if="profileLoadFailed" class="notice mb-5">
            作者资料暂时加载失败，部分关系操作已临时禁用。刷新页面或稍后再试。
          </div>

          <div class="mb-5 flex flex-wrap items-center justify-between gap-3">
            <div class="flex flex-wrap gap-2" role="tablist" aria-label="主页分栏">
              <button
                v-for="(item, index) in USER_TAB_ITEMS"
                :key="item.value"
                type="button"
                role="tab"
                class="blueprint-tab"
                :class="{ 'is-active': activeTab === item.value }"
                :aria-selected="activeTab === item.value"
                :tabindex="activeTab === item.value ? 0 : -1"
                @click="updateActiveTab(item.value)"
                @keydown="handleTabKeydown($event, index)"
              >
                {{ item.label }}
              </button>
            </div>
          </div>

          <template v-if="activeTab === 'articles'">
            <!-- 只搜这位作者的文章：端点仍是同一个（type=3 自带 author_id 过滤），
                 关键词随 params 进指纹，翻页与搜索互不覆盖。 -->
            <form class="profile-article-tools" role="search" @submit.prevent="applyArticleSearch">
              <NInput
                v-model:value="articleKeywordDraft"
                class="profile-article-tools__input"
                size="small"
                clearable
                placeholder="搜索这位作者的文章"
                aria-label="搜索这位作者的文章"
                @keyup.enter="applyArticleSearch"
              />
              <NButton size="small" type="primary" secondary attr-type="submit">搜索</NButton>
              <NButton v-if="articleKeyword" size="small" quaternary @click="clearArticleSearch">清除</NButton>
              <span v-if="articleKeyword" class="profile-article-tools__hint tabular-nums">
                「{{ articleKeyword }}」· {{ articleTotal }} 篇
              </span>
            </form>

            <div ref="articleListRef" class="profile-article-list">
              <!-- 结果区骨架优先：文章流还在路上时先出占位，不再用「加载中…」空态代替版式。 -->
              <div v-if="articlePending && !articles.length" class="space-y-4">
                <LoadingSkeleton :rows="3" variant="card" label="作者文章正在加载" />
              </div>
              <div v-else-if="articles.length" class="space-y-4">
                <ArticleFeedItem
                  v-for="article in articles"
                  :key="article.id"
                  :article="article"
                  variant="list"
                  :show-author="false"
                />
              </div>
              <ProfileEmptyState
                v-else
                size="md"
                :pending="articlePending"
                :title="articlePending ? '正在加载作者文章' : articleKeyword ? '没有匹配的文章' : '这位作者还没有公开文章'"
                :description="
                  articlePending
                    ? '文章流正在读取，稍候会自动出现。'
                    : articleKeyword
                      ? '换个关键词试试，或者清除搜索看全部文章。'
                      : '作者还没有发布公开文章，可以先看收藏架或关注/粉丝列表。'
                "
                :hints="articlePending || articleKeyword ? [] : ['公开文章才会出现在这里，草稿与私密文章不会展示。']"
              >
                <NuxtLink v-if="!articleKeyword" to="/search" class="blueprint-link">去搜索其他人的文章</NuxtLink>
              </ProfileEmptyState>
            </div>

            <div v-if="articleTotalPages > 1" class="profile-pager">
              <NButton size="small" secondary :disabled="articlePage <= 1" @click="goArticlePage(articlePage - 1)">
                上一页
              </NButton>
              <!-- 页码下拉：文章多的作者翻到第 7 页得点六次，直接选页才用得下去。 -->
              <NSelect
                class="profile-pager__select"
                size="small"
                :value="articlePage"
                :options="articlePageOptions"
                :consistent-menu-width="false"
                data-role="article-page-select"
                @update:value="goArticlePage" />
              <span class="profile-pager__status tabular-nums">共 {{ articleTotalPages }} 页</span>
              <NButton
                size="small"
                secondary
                :disabled="articlePage >= articleTotalPages"
                @click="goArticlePage(articlePage + 1)">
                下一页
              </NButton>
            </div>
          </template>

          <ProfileCollectionShelf
            v-else-if="activeTab === 'favorites'"
            :folders="favoriteFolders?.list || []"
            :active-folder-id="favoriteFolderId"
            :articles="favoriteArticles?.list || []"
            :pending="favoriteFoldersPending || favoriteArticlesPending"
            :failed="Boolean(favoriteArticlesError)"
            :locked="favoriteLocked"
            locked-title="收藏夹暂未公开"
            locked-description="这位作者把收藏夹设成了私密状态，所以目前只能查看文章流与基础成就。"
            @update:active-folder-id="favoriteFolderId = $event"
          />

          <ProfileCategoryExplorer
            v-else-if="activeTab === 'categories'"
            v-model:active-category-id="activeCategoryId"
            :categories="categories"
            :articles="categoryArticles"
            :pending="categoriesPending"
            :articles-pending="categoryArticlesPending"
            :articles-failed="categoryArticlesFailed"
            :failed="categoriesLoadFailed"
          />

          <ProfileRelationList
            v-else-if="activeTab === 'follow'"
            title="关注列表"
            :items="followData?.list || []"
            :pending="followPending"
            :locked="followLocked"
            :locked-title="authStore.isLoggedIn ? '关注列表暂未公开' : '登录后查看关注列表'"
            :locked-description="
              authStore.isLoggedIn
                ? '这位作者关闭了关注列表公开，当前登录用户无权查看。'
                : '登录后即可查看这位作者的关注列表。'
            "
          >
            <template v-if="!authStore.isLoggedIn" #locked-actions>
              <NButton size="small" type="primary" @click="uiStore.openAuthModal()">立即登录</NButton>
            </template>
          </ProfileRelationList>

          <ProfileRelationList
            v-else-if="activeTab === 'fans'"
            title="粉丝列表"
            :items="fansData?.list || []"
            :pending="fansPending"
            :locked="fansLocked"
            :locked-title="authStore.isLoggedIn ? '粉丝列表暂未公开' : '登录后查看粉丝列表'"
            :locked-description="
              authStore.isLoggedIn
                ? '这位作者关闭了粉丝列表公开，当前登录用户无权查看。'
                : '登录后即可查看这位作者的粉丝列表。'
            "
          >
            <template v-if="!authStore.isLoggedIn" #locked-actions>
              <NButton size="small" type="primary" @click="uiStore.openAuthModal()">立即登录</NButton>
            </template>
          </ProfileRelationList>

          <ProfileEmptyState
            v-else
            size="md"
            title="当前分栏不可用"
            description="这个分栏暂时没有内容，请切换到其他内容继续浏览。"
            :hints="['文章、收藏、分类、关注、粉丝五个分栏互不影响。']"
          />
        </section>
      </div>

      <input id="profile-sidebar-toggle" ref="profileDrawerToggleRef" class="sidebar-drawer-toggle" type="checkbox" aria-label="打开个人资料">
      <label class="sidebar-edge-tab sidebar-edge-tab--right" for="profile-sidebar-toggle" role="button" tabindex="0" @keydown="activateClickable">
        <span class="sidebar-edge-tab__label">资料</span>
      </label>
      <label class="sidebar-drawer-scrim" for="profile-sidebar-toggle" aria-label="关闭个人资料"></label>

      <aside class="profile-sidebar sidebar-drawer" data-drawer-label="个人资料">
        <label class="sidebar-drawer-close" for="profile-sidebar-toggle" aria-label="收起个人资料" role="button" tabindex="0" @keydown="activateClickable">
          <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true"><path d="M18 6l-12 12M6 6l12 12" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" /></svg>
        </label>
        <section class="blueprint-panel">
          <div class="section-title">个人成就</div>
          <div class="mt-4 blueprint-divider">
            <div class="sidebar-list-row">
              <span class="text-ink-muted">文章数</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.article_count || 0) }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">主页访问量</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.view_count || 0) }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">累计被阅读</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.article_visited_count || 0) }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">累计被赞</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.digg_count || 0) }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">累计被收藏</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.favor_count || 0) }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">累计被评论</span>
              <strong class="text-ink tabular-nums">{{ formatCount(profile?.comment_count || 0) }}</strong>
            </div>
          </div>
        </section>

        <section class="blueprint-panel">
          <div class="section-title">公开设置</div>
          <div class="mt-4 flex flex-wrap gap-2">
            <span v-for="badge in visibilityBadges" :key="badge" class="blueprint-chip">{{ badge }}</span>
          </div>
          <div class="mt-4 blueprint-divider">
            <div class="sidebar-list-row">
              <span class="text-ink-muted">加入信息</span>
              <strong class="text-ink">{{ profile?.place || "未填写地区" }}</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">代码年龄</span>
              <strong class="text-ink tabular-nums">{{ profile?.code_age || 0 }} 年</strong>
            </div>
            <div class="sidebar-list-row blueprint-divider">
              <span class="text-ink-muted">关系状态</span>
              <span class="blueprint-chip">{{ relationText }}</span>
            </div>
          </div>
        </section>

        <section class="blueprint-panel">
          <div class="section-title">资料摘要</div>
          <p class="mt-4 text-sm leading-prose text-ink-muted">
            {{
              profileAbstractText ||
              "这位作者暂时还没有补充个人简介。你可以先从文章流、收藏夹或关系分栏了解他的内容偏好。"
            }}
          </p>
          <div class="mt-4 flex flex-wrap items-center gap-3">
            <NuxtLink to="/search" class="blueprint-link">回到文章流</NuxtLink>
          </div>
        </section>
      </aside>
    </div>
  </div>
</template>


