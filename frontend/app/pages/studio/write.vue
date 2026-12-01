<script setup lang="ts">
import type { ArticleHeadingAnchor } from "~/composables/useArticleMarkdown";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useDebounce } from "@vueuse/core";
import { activateClickable } from "~/utils/activateClickable";
import { useMessage } from "naive-ui";
import ArticleScoreModal from "~/components/article/ArticleScoreModal.vue";
import ImageCropDialog from "~/components/studio/ImageCropDialog.vue";
import StudioAiAssistPanel from "~/components/studio/StudioAiAssistPanel.vue";
import StudioSelectionAiToolbar from "~/components/studio/StudioSelectionAiToolbar.vue";
import StudioWritePreview from "~/components/studio/StudioWritePreview.vue";
import StudioWritePublishDialog from "~/components/studio/StudioWritePublishDialog.vue";
import StudioWriteToc from "~/components/studio/StudioWriteToc.vue";
import StudioWriteHeader from "~/components/studio/StudioWriteHeader.vue";
import { useStudioEditorCommands } from "~/composables/useStudioEditorCommands";
import { useStudioAiAssist } from "~/composables/useStudioAiAssist";
import { useStudioArticle } from "~/composables/useStudioArticle";
import { useStudioPublish } from "~/composables/useStudioPublish";
import type { QualityRejectionDetails } from "~/composables/useStudioPublish";
import { useStudioScore } from "~/composables/useStudioScore";
import { useStudioToolbar } from "~/composables/useStudioToolbar";
import { updateArticle } from "~/services/article";
import type { getArticleScoreDetail } from "~/services/ai";
import { regenerateArticleScore } from "~/services/ai";
import { resolveAvatarInitial } from "~/utils/avatar";
import { COVER_SHAPE_RATIO_TEXT, COVER_SHAPE_TARGET } from "~/utils/imageShaping";
import { DRAFT_DISABLED_NOTICE } from "~/utils/writePolicy";
import { MAX_ARTICLE_TAGS } from "~/constants/articleTags";
import { useSiteStore } from "~/stores/site";

import katexCssUrl from "katex/dist/katex.min.css?url";
import { errorMessage } from "~/utils/errorMessage";

definePageMeta({
  layout: "write",
  middleware: "auth",
});


const router = useRouter();
const authStore = useAuthStore();
const message = useMessage();
// 站点「发布与展示」开关（ADR-0015 决策 2）。服务端判定是唯一边界，
// 这里只做体验：发布关闭时说明原因、草稿关闭时编辑器只读。
const {
  policy: writePolicy,
  readOnly: writeReadOnly,
  notices: writePolicyNotices,
} = useArticleWritePolicy();

const siteStore = useSiteStore();

/**
 * 一篇文章最多可选几个标签：真值来自站点配置（`site.article.max_tags_per_article`），
 * 读不到才回落 constants 的兜底值。真正拦人的仍是后端 —— 这里只负责把"上限是多少"
 * 提前写在脸上，别让作者选到第 6 个才被拒。
 */
const maxArticleTags = computed(
  () =>
    siteStore.runtimeConfig?.article?.max_tags_per_article ?? MAX_ARTICLE_TAGS,
);

/**
 * 站点是否开着「文章质量评分」（2026-11-28）。
 *
 * 关掉之后写稿页不显示任何分数痕迹：评分面板、维度分、以及"质量驳回维度"
 * 整块隐藏（闸门关闭后也不可能出现质量驳回）。
 */
const scoreEnabled = computed(
  () => siteStore.runtimeConfig?.article?.score_enabled !== false,
);
const editorTextareaRef = ref<HTMLTextAreaElement | null>(null);
const shadowPreviewRef = ref<{ scrollToHeading: (id: string) => boolean } | null>(null);
const previewHeadings = ref<ArticleHeadingAnchor[]>([]);

if (!authStore.profileId) {
  await authStore.fetchCurrentUser();
}

const pendingState = reactive({
  draft: false,
  publish: false,
  ai: false,
  cover: false,
});

// 文章数据域见 composable：表单、编辑态回填、tag/分类选项、封面上传、提交载荷。
//
// 这些状态**只能一起搬**：hydrate 写 form、封面写 form.cover_image_id、
// 提交读整个 form。留在页面里时，"谁改了这个字段"要靠通读 1200 行才能回答。
const {
  form,
  articleTitleModel,
  articleContentModel,
  editArticleId,
  isEditMode,
  hydratedArticleId,
  tagOptions,
  tagOptionsError,
  categoryOptions,
  categoryOptionsError,
  categoryCreating,
  createCategoryInline,
  isLoggedIn,
  editingArticle,
  coverPreviewUrl,
  coverDisplayPreviewUrl,
  coverUploadStage,
  coverError,
  coverDirty,
  coverImageSize,
  clearCoverSelection,
  handleCoverFileChange,
  coverCropRequest,
  coverCropPreviewUrl,
  confirmCoverCrop,
  cancelCoverCrop,
  buildArticlePayload,
  canSubmit,
  contentStats,
  tocItems,
  canOpenArticleScore,
  currentArticlePublishStatus,
  draftActionLabel,
  publishActionLabel,
  isPublishingLocked,
  pendingReview,
} = await useStudioArticle({ pendingState, message, previewHeadings });

const articleScoreModalOpen = ref(false);
const articleScoreLoading = ref(false);
const articleScoreRefreshing = ref(false);
const articleScoreData = ref<Awaited<ReturnType<typeof getArticleScoreDetail>> | null>(null);

const showToc = ref(true);

// 窄屏默认收起目录，避免一进来就盖住编辑器。
onMounted(() => {
  if (window.matchMedia("(max-width: 1100px)").matches) showToc.value = false;
});
const viewMode = ref<"split" | "editor" | "preview">("split");
const publishVisible = ref(false);
// 预览主题已退场（票 212）：创作预览与阅读页共用同一套正文主题（shadow root 内置的
// token 主题）。这里只剩发布弹窗的可见性选项与 katex 基线样式 —— 后者是公式排版依赖。
const visibilityOptions = [
  { label: "公开展示", value: "visible" },
  { label: "仅自己可见", value: "user_hidden" },
];
const writePreviewStyleHrefs = [katexCssUrl];


const currentUserInitial = computed(() => resolveAvatarInitial(authStore.profileName, "我"));



watch(editArticleId, () => {
  articleScoreData.value = null;
  articleScoreModalOpen.value = false;
});

const debouncedContent = useDebounce(computed(() => form.content), 300);

const writeBodyClass = computed(() => ({
  "write-page__body--hide-toc": !showToc.value,
  "write-page__body--editor-only": viewMode.value === "editor",
  "write-page__body--preview-only": viewMode.value === "preview",
}));



const editorCommands = useStudioEditorCommands({ form, textareaRef: editorTextareaRef });
// 页面自己只用这两个：@keydown 的处理器与"聚焦到底部"。
// 其余命令由 useStudioToolbar 拿去接线，页面不需要知道它们存在。
const { focusEditor, handleEditorShortcuts } = editorCommands;

// AI 面板（选区浮层 + 动作执行 + 元信息补全）见 composable。
const {
  aiPanelVisible,
  aiPanelAction,
  aiStyleInstruction,
  aiSelectionContext,
  aiOverwriteResult,
  aiDiagnoseResult,
  aiErrorMessage,
  aiPanelBusy,
  aiCanSubmit,
  handleAiToolOpen,
  handleSelectionToolbarAction,
  handleEditorSelectionChange,
  handleAiPanelRun,
  handleAiReplace,
  handleAiInsertBelow,
  handleAiCopyResult,
  handleAiPanelVisibility,
  handleAiAssist,
  selectionOverlay,
} = useStudioAiAssist({
  content: articleContentModel,
  title: articleTitleModel,
  textareaRef: editorTextareaRef,
  focusEditor,
  form,
  pendingState,
  publishVisible,
  viewMode,
  categoryOptions,
  tagOptions,
  message,
});

// 评分弹窗的数据加载见 composable（三个入口共用一套 loading 状态）。
const { handleOpenArticleScore: openScoreRaw } = useStudioScore({
  modalOpen: articleScoreModalOpen,
  loading: articleScoreLoading,
  data: articleScoreData,
  articleId: editArticleId,
  message,
});

/**
 * 评分入口（2026-11-28）：站点关掉「文章质量评分」时**整块不生效**。
 *
 * 按钮在 StudioWriteHeader 里按 canOpenScore && scoreEnabled 置灰，这里再守一道：
 * 热键、未来的新入口都可能绕过按钮直接调进来。
 */
function handleOpenArticleScore() {
  if (!scoreEnabled.value) {
    return;
  }
  openScoreRaw();
}

// handleRefreshArticleScore 留在页面而不是 composable：它跨两个域 ——
// 先"必要时把当前内容存成草稿"（文章域 + 发布域），再请求重新评分（评分域）。
// 强行注入 5 个依赖塞进 useStudioScore，会让那个模块变成什么都懂的上帝对象。
async function handleRefreshArticleScore() {
  if (!editArticleId.value) {
    message.info("请先保存文章后再重新获取评分。");
    return;
  }

  // 自动保存草稿这一步也要尊重站点开关：草稿关闭时不能借"重新评分"偷偷保存。
  // 文案复用编辑器顶部那条站点策略说明，避免同一件事两套说法。
  if (writeReadOnly.value) {
    message.warning(DRAFT_DISABLED_NOTICE);
    return;
  }

  articleScoreRefreshing.value = true;
  try {
    if (currentArticlePublishStatus.value !== 1) {
      await updateArticle(editArticleId.value, buildArticlePayload(1));
      if (editingArticle.value) {
        editingArticle.value = {
          ...editingArticle.value,
          title: form.title.trim(),
          abstract: form.abstract.trim(),
          content: form.content,
          comments_toggle: form.comments_toggle,
          category_id: form.category_id ?? null,
          tag_ids: [...form.tag_ids],
          cover_image_id: form.cover_image_id,
          cover: coverPreviewUrl.value || editingArticle.value.cover,
          publish_status: 1,
          status: 1,
          visibility_status: form.visibility_status,
        };
      }
      hydratedArticleId.value = editArticleId.value;
      coverDirty.value = false;
      message.success("当前文章已自动保存为草稿");
    }

    articleScoreData.value = await regenerateArticleScore({
      article_id: editArticleId.value,
      title: form.title.trim() || undefined,
      content: form.content.trim() || undefined,
    });
    message.success("已重新获取最新评分");
  } catch (error) {
    message.error(errorMessage(error, "重新获取评分失败"));
  } finally {
    articleScoreRefreshing.value = false;
  }
}

// 提交流程见 composable（新建/编辑 × 草稿/发布 的 6 条分支集中在一处）。
const { submitArticle, scoring } = useStudioPublish({
  canSubmit,
  pendingState,
  isEditMode,
  editArticleId,
  publishVisible,
  visibilityStatus: () => form.visibility_status,
  buildPayload: buildArticlePayload,
  message,
  router,
  // 站点策略：草稿/发布开关关闭时在这里拦一道，避免"点了才知道不行"。
  policy: writePolicy,
  // 质量不达标：把分数、差额与问题列表留在发布弹窗里，作者照着改（票 306）。
  onQualityRejected: (details) => {
    qualityRejection.value = details;
  },
});

/** 最近一次「质量不达标」的完整结论；成功提交或重新打开弹窗时清空。 */
const qualityRejection = ref<QualityRejectionDetails | null>(null);
watch(publishVisible, (open) => {
  if (open) qualityRejection.value = null;
});

// 工具栏分发见 composable（按钮 key → 插片段 / 改视图 / 开 AI）。
const {
  handleToolOption,
  handleToolClick,
  handleRightToolClick,
  handleTocJump,
  handlePreviewHeadingsChange,
} = useStudioToolbar({
  editor: editorCommands,
  showToc,
  viewMode,
  previewRef: shadowPreviewRef,
  previewHeadings,
  openAi: (action) => void handleAiToolOpen(action),
});

useSeoMeta({
  title: "创作系统 - 写文章",
  description: "专注于内容本身的双栏 Markdown 创作工作台。",
});
useNoIndexPage();
</script>

<template>
  <div class="write-page">
    <StudioWriteHeader
      v-model:title="form.title"
      :draft-pending="pendingState.draft"
      :draft-label="draftActionLabel"
      :draft-disabled="!writePolicy.allowDraft"
      :publish-disabled="!writePolicy.allowPublish"
      :title-readonly="writeReadOnly"
      :is-edit-mode="isEditMode"
      :can-open-score="canOpenArticleScore && scoreEnabled"
      :show-toc="showToc"
      :view-mode="viewMode"
      :profile-id="authStore.profileId || ''"
      :profile-avatar="authStore.profileAvatar"
      :profile-name="authStore.profileName"
      :profile-initial="currentUserInitial"
      @open-score="handleOpenArticleScore"
      @save-draft="submitArticle(1)"
      @open-publish="publishVisible = true"
      @tool-click="handleToolClick"
      @tool-option="handleToolOption"
      @right-tool="handleRightToolClick" />

    <!-- 站点策略说明：发布/草稿开关关闭时，先说清"为什么不能写"。
         放在顶栏之下、正文之上，直接访问编辑器（入口已隐藏）时才看得到。 -->
    <div v-if="writePolicyNotices.length" class="write-page__policy" role="status">
      <p v-for="notice in writePolicyNotices" :key="notice">{{ notice }}</p>
    </div>

    <button
      type="button"
      class="write-toc-tab"
      :class="{ 'is-hidden': showToc }"
      :aria-expanded="showToc"
      @click="showToc = !showToc"
    >
      目录
    </button>
    <div
      v-if="showToc"
      class="write-toc-scrim"
      aria-hidden="true"
      @click="showToc = false"
    />

    <main class="write-page__body" :class="writeBodyClass">
      <!-- 窄屏：预览栏收成右侧抽屉（与目录抽屉同一套开合），用贴边「预览」窄标唤出。 -->
      <input id="write-preview-toggle" class="write-preview-toggle" type="checkbox" aria-label="打开预览">
      <label class="write-preview-tab" for="write-preview-toggle" role="button" tabindex="0" @keydown="activateClickable">
        预览
      </label>
      <label class="write-preview-scrim" for="write-preview-toggle" aria-label="关闭预览"></label>

      <StudioWriteToc
        :visible="showToc"
        :items="tocItems"
        @jump="handleTocJump"
        @close="showToc = false" />

      <section class="write-page__pane write-page__pane--editor" data-agent-deny="true">
        <textarea
          ref="editorTextareaRef"
          v-model="form.content"
          class="write-page__textarea"
          data-agent-deny="true"
          :readonly="writeReadOnly"
          :aria-readonly="writeReadOnly"
          placeholder="从这里开始写作…"
          @keydown="handleEditorShortcuts"
          @keyup="handleEditorSelectionChange"
          @mouseup="handleEditorSelectionChange"
          @select="handleEditorSelectionChange"
          @scroll="handleEditorSelectionChange" />
      </section>

      <StudioWritePreview
        ref="shadowPreviewRef"
        :empty="!form.content.trim()"
        :source="debouncedContent"
        :extra-style-hrefs="writePreviewStyleHrefs"
        @headings-change="handlePreviewHeadingsChange" />
      <label
        class="write-preview-close"
        for="write-preview-toggle"
        aria-label="收起预览"
        role="button"
        tabindex="0"
        @keydown="activateClickable">
        ×
      </label>
    </main>

    <footer class="write-page__statusbar">
      <div class="write-page__status-metrics">
        <span>字符 {{ contentStats.raw }}</span>
        <span>正文 {{ contentStats.pure }}</span>
        <span>行数 {{ contentStats.lines }}</span>
        <span>目录 {{ previewHeadings.length }}</span>
      </div>
      <span class="write-page__status-view">
        {{ viewMode === 'split' ? '双栏视图' : viewMode === 'editor' ? '仅编辑区' : '仅预览区' }}
      </span>
    </footer>

    <StudioSelectionAiToolbar
      :show="selectionOverlay.visible"
      :top="selectionOverlay.top"
      :left="selectionOverlay.left"
      @action="handleSelectionToolbarAction" />

    <StudioAiAssistPanel
      :show="aiPanelVisible"
      :action="aiPanelAction"
      :selection="aiSelectionContext"
      :style-instruction="aiStyleInstruction"
      :overwrite-result="aiOverwriteResult"
      :diagnose-result="aiDiagnoseResult"
      :pending="aiPanelBusy"
      :error-message="aiErrorMessage"
      :can-submit="aiCanSubmit"
      @update:show="handleAiPanelVisibility"
      @update:style-instruction="aiStyleInstruction = $event"
      @run="handleAiPanelRun"
      @replace="handleAiReplace"
      @insert-below="handleAiInsertBelow"
      @copy="handleAiCopyResult" />

    <ArticleScoreModal
      v-if="scoreEnabled"
      v-model:show="articleScoreModalOpen"
      title="文章质量评分"
      :loading="articleScoreLoading"
      :refreshing="articleScoreRefreshing"
      :data="articleScoreData"
      :allow-refresh="Boolean(editArticleId)"
      refresh-label="重新获取（自动保存文章为草稿）"
      empty-text="当前还没有历史评分缓存，可以点击“重新获取”生成最新评分。"
      @refresh="handleRefreshArticleScore" />

    <StudioWritePublishDialog
      v-model:show="publishVisible"
      v-model:category-id="form.category_id"
      v-model:tag-ids="form.tag_ids"
      v-model:abstract-text="form.abstract"
      v-model:comments-toggle="form.comments_toggle"
      v-model:visibility="form.visibility_status"
      :max-tags="maxArticleTags"
      :locked="isPublishingLocked"
      :draft-pending="pendingState.draft"
      :publish-pending="pendingState.publish"
      :draft-disabled="!writePolicy.allowDraft"
      :publish-disabled="!writePolicy.allowPublish"
      :ai-pending="pendingState.ai"
      :cover-uploading="pendingState.cover"
      :cover-preview-url="coverDisplayPreviewUrl"
      :cover-stage="coverUploadStage"
      :cover-error="coverError"
      :cover-size="coverImageSize"
      :category-options="categoryOptions || []"
      :category-error="categoryOptionsError"
      :tag-options="tagOptions || []"
      :tag-error="tagOptionsError"
      :visibility-options="visibilityOptions"
      :can-create-category="isLoggedIn"
      :category-creating="categoryCreating"
      :on-create-category="createCategoryInline"
      :draft-label="draftActionLabel"
      :publish-label="scoring ? '提交中…' : publishActionLabel"
      :quality-rejection="qualityRejection"
      :pending-review="pendingReview"
      :on-cover-change="handleCoverFileChange"
      :on-clear="clearCoverSelection"
      @submit="submitArticle"
      @ai-fill="handleAiAssist" />

    <ImageCropDialog
      :show="coverCropRequest !== null"
      :src="coverCropPreviewUrl"
      :image-width="coverCropRequest?.width ?? 0"
      :image-height="coverCropRequest?.height ?? 0"
      :target="COVER_SHAPE_TARGET"
      :ratio-text="COVER_SHAPE_RATIO_TEXT"
      title="裁剪文章封面（固定 16:9）"
      @confirm="confirmCoverCrop"
      @cancel="cancelCoverCrop" />
  </div>
</template>

<style scoped src="../../assets/css/studio-write.css"></style>



