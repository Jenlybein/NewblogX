<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, unref, watch } from "vue";
import {
  IconAlertTriangle,
  IconArrowUp,
  IconCheck,
  IconLock,
  IconMessagePlus,
  IconPlayerStopFilled,
  IconPointer,
  IconShieldCheck,
  IconSparkles,
  IconX,
} from "@tabler/icons-vue";
import { AnimatePresence, Motion } from "motion-v";
import katexCssUrl from "katex/dist/katex.min.css?url";

import MarkdownRenderSurface from "~/components/common/MarkdownRenderSurface.vue";
import {
  JELLY_ARTICLE_QUICK_ACTIONS,
  JELLY_PANEL_ERROR_TEXTS,
  JELLY_PANEL_REMOTE_LOCK_TEXT,
  JELLY_QUICK_QUESTIONS,
  useJellyPanel,
  type JellyArticleQuickAction,
} from "~/composables/useJellyPanel";
import { useJellyPanelResize } from "~/composables/useJellyPanelResize";
import { usePointerSpecular } from "~/composables/usePointerSpecular";
import type { JellyAssistantApi } from "~/composables/useJellyAssistant";
import {
  JELLY_LAUNCHER_SIZE,
  JELLY_VIEWPORT_MARGIN,
  JELLY_WRITE_BOTTOM_OFFSET,
} from "~/composables/useJellyAssistant";
import type { JellyReaderContextApi } from "~/composables/useJellyReaderContext";
import type { SiteAiInfo } from "~/types/api";
import type { JellyActionCard, JellyActionCardStatus } from "~/utils/jellyChatSync";
import { brandAiName, brandAssetUrl } from "~/utils/brand";
import { MOTION_DURATIONS_MS, MOTION_EASE, motionSeconds } from "~/utils/motion";

const props = defineProps<{
  assistant: JellyAssistantApi;
  readerContext?: JellyReaderContextApi | null;
  aiInfo?: SiteAiInfo | null;
  /** 创作页底部有状态栏时，桌面面板与浮球同步抬高底距。 */
  avoidBottomBar?: boolean;
}>();

const panel = useJellyPanel({
  assistant: props.assistant,
  readerContext: props.readerContext,
  getQuickPrompts: () => props.aiInfo?.quick_prompts ?? [],
  onRemoteAuthChanged: (userId) => {
    try {
      useAuthStore().syncFromRemoteAuth(userId);
    } catch {
      // 单测隔离环境未注册 Pinia 时忽略 store 同步。
    }
  },
});

const { handlePointerMove } = usePointerSpecular();
const {
  isOpen,
  isAvailable,
  messages,
  draft,
  pending,
  remoteGenerating,
  canSend,
  showEmptyState,
  send,
  stop,
  clear,
  retryExpired,
  fillDraft,
  closePanel,
  handleComposerKeydown,
} = panel;

const quickQuestions = computed<readonly string[]>(() => {
  const fromPanel = unref(panel.quickQuestions);
  return fromPanel && fromPanel.length > 0 ? fromPanel : JELLY_QUICK_QUESTIONS;
});

const isArticleScope = computed(() => Boolean(panel.isArticleScope?.value));
const selectedText = computed(() => panel.selectedText?.value ?? "");
const domAgentAllowed = computed(() => Boolean(panel.domAgentAllowed?.value));
const domAgentMode = computed(() => panel.domAgentMode?.value ?? "none");
const domAllowedActions = computed<readonly string[]>(() => unref(panel.domAllowedActions) ?? []);
const domModeEnabled = computed(() => Boolean(panel.domModeEnabled?.value));
const isForbiddenDomPage = computed(() => Boolean(panel.isForbiddenDomPage?.value));
const isReadOnlyGuideDomPage = computed(() => Boolean(panel.isReadOnlyGuideDomPage?.value));
const canToggleDomMode = computed(() => Boolean(panel.canToggleDomMode?.value));

const DOM_ACTION_SUMMARY_LABELS: Record<string, string> = {
  like_favorite: "点赞/收藏（直接执行）",
  folder_manage: "收藏夹与分类",
  relation_single: "单次关注/取关",
  article_write: "写作与草稿",
  comment_post: "发评论",
  direct_message: "发私信",
};

const domTierLabel = computed(() => {
  if (isForbiddenDomPage.value) return "安全禁区";
  if (isReadOnlyGuideDomPage.value) return "只读指引";
  if (domAgentMode.value === "full") return "站长全控";
  if (domAgentMode.value === "readonly") return "已登录可用";
  return "未授权";
});

const domPermissionDescription = computed(() => {
  if (isForbiddenDomPage.value) {
    return "当前页面属于安全隔离禁区，已自动禁用页面操控。";
  }
  if (isReadOnlyGuideDomPage.value) {
    return "当前位于账号设置页：仅允许浏览与切换分栏指引，禁止修改任何个人资料或安全设置。";
  }
  const labels = domAllowedActions.value
    .map((key) => DOM_ACTION_SUMMARY_LABELS[key])
    .filter((label): label is string => Boolean(label));
  if (!labels.length) {
    return "开启后仅允许虚拟指针浏览、滚动与站内导航，所有页面写操作已在后台关闭。";
  }
  return `开启后由虚拟指针操作页面；当前开放：${labels.join("、")}（其它写操作需确认，改资料/退登/批量取关恒禁止）。`;
});

const domTriggerTooltip = computed(() => {
  if (isForbiddenDomPage.value) return "页面操作权限（当前页禁用）";
  if (isReadOnlyGuideDomPage.value) {
    return domModeEnabled.value ? "页面操作权限（只读指引已开启）" : "页面操作权限（仅只读指引）";
  }
  return domModeEnabled.value ? "页面操作权限（已开启）" : "页面操作权限（未开启）";
});

const articleQuickActions = computed<readonly JellyArticleQuickAction[]>(
  () => panel.articleQuickActions ?? JELLY_ARTICLE_QUICK_ACTIONS,
);
const quickActionDisabled = computed(() => pending.value || remoteGenerating.value);

const emptySuggestions = computed<
  Array<{ key: string; label: string; kind: "article"; action: JellyArticleQuickAction } | { key: string; label: string; kind: "question"; text: string }>
>(() => {
  if (isArticleScope.value) {
    return articleQuickActions.value.slice(0, 3).map((action) => ({
      key: action.intentHint,
      label: action.label,
      kind: "article" as const,
      action,
    }));
  }
  return quickQuestions.value.slice(0, 3).map((text) => ({
    key: text,
    label: text,
    kind: "question" as const,
    text,
  }));
});

/** 底部复合输入框左侧两个单图标菜单的互斥展开态。 */
type ComposerPopover = "suggestions" | "dom" | null;
const openPopover = ref<ComposerPopover>(null);
const composerRef = ref<HTMLTextAreaElement | null>(null);
const composerAreaRef = ref<HTMLElement | null>(null);

function togglePopover(target: Exclude<ComposerPopover, null>) {
  activeTooltip.value = null;
  openPopover.value = openPopover.value === target ? null : target;
}

function closePopover() {
  openPopover.value = null;
}

function handleToggleDomMode() {
  if (!canToggleDomMode.value) return;
  panel.toggleDomMode?.();
}

function handleArticleQuickAction(action: JellyArticleQuickAction) {
  if (quickActionDisabled.value) return;
  closePopover();
  if (panel.sendQuickAction) {
    void panel.sendQuickAction(action);
    return;
  }
  void send(action.prompt);
}

function handleSelectQuestion(question: string) {
  closePopover();
  fillDraft(question);
  void nextTick(() => composerRef.value?.focus());
}

function handleClearSelectedText() {
  panel.clearSelectedText?.();
}

/** 图标工具条悬浮 Tooltip：首次 220ms 防划过闪烁，同组相邻图标 0ms 即时切换。 */
const activeTooltip = ref<string | null>(null);
let tooltipWarmed = false;
let tooltipShowTimer: ReturnType<typeof setTimeout> | null = null;
let tooltipCoolTimer: ReturnType<typeof setTimeout> | null = null;

function clearTooltipTimers() {
  if (tooltipShowTimer !== null) {
    clearTimeout(tooltipShowTimer);
    tooltipShowTimer = null;
  }
  if (tooltipCoolTimer !== null) {
    clearTimeout(tooltipCoolTimer);
    tooltipCoolTimer = null;
  }
}

function showTooltip(id: string) {
  if (openPopover.value !== null) return;
  clearTooltipTimers();
  if (tooltipWarmed) {
    activeTooltip.value = id;
    return;
  }
  tooltipShowTimer = setTimeout(() => {
    tooltipShowTimer = null;
    tooltipWarmed = true;
    activeTooltip.value = id;
  }, 220);
}

function hideTooltip(id: string) {
  if (tooltipShowTimer !== null) {
    clearTimeout(tooltipShowTimer);
    tooltipShowTimer = null;
  }
  if (activeTooltip.value === id) {
    activeTooltip.value = null;
  }
  if (tooltipCoolTimer !== null) {
    clearTimeout(tooltipCoolTimer);
  }
  tooltipCoolTimer = setTimeout(() => {
    tooltipCoolTimer = null;
    tooltipWarmed = false;
  }, 200);
}

/**
 * 醒目确认操作停靠条：将所有 pending / running / failed 的确认项从消息流中抽离，
 * 固定停靠在输入区正上方；已确认 / 已取消的记录则在原消息末尾保留单行轻回执。
 */
interface DockedActionEntry {
  messageId: string;
  card: JellyActionCard;
}

function isActionActive(status: JellyActionCardStatus): boolean {
  return status === "pending" || status === "running" || status === "failed";
}

const dockedActions = computed<DockedActionEntry[]>(() => {
  const entries: DockedActionEntry[] = [];
  for (const message of messages.value) {
    if (!message.actions?.length) continue;
    for (const card of message.actions) {
      if (isActionActive(card.status)) {
        entries.push({ messageId: message.id, card });
      }
    }
  }
  return entries;
});

function settledActionsOf(actions?: JellyActionCard[]): JellyActionCard[] {
  if (!actions?.length) return [];
  return actions.filter((card) => !isActionActive(card.status));
}

function isHighRiskAction(card: JellyActionCard): boolean {
  return card.status === "failed" || card.params?.risk === "high";
}

function actionCardStatusLabel(status: JellyActionCardStatus): string {
  switch (status) {
    case "pending":
      return "待确认";
    case "running":
      return "执行中…";
    case "confirmed":
      return "已执行";
    case "dismissed":
      return "已取消";
    case "failed":
      return "执行失败";
  }
}

function actionCardDetail(card: JellyActionCard): string {
  const params = card.params || {};
  if (card.action === "create_draft_with_outline") {
    const outline = typeof params.outline_markdown === "string" ? params.outline_markdown.trim() : "";
    return outline ? outline.slice(0, 140) : "";
  }
  if (card.action === "like_article" || card.action === "bookmark_article") {
    const title = typeof params.title === "string" ? params.title.trim() : "";
    const articleId = typeof params.article_id === "string" ? params.article_id.trim() : "";
    return title ? `目标文章：${title}` : articleId ? `文章 ID：${articleId}` : "";
  }
  if (card.action === "follow_author") {
    const nickname = typeof params.nickname === "string" ? params.nickname.trim() : "";
    const userId = typeof params.user_id === "string" ? params.user_id.trim() : "";
    return nickname ? `目标作者：${nickname}` : userId ? `用户 ID：${userId}` : "";
  }
  if (card.action === "dom_click") {
    const targetLabel = typeof params.target_label === "string" ? params.target_label.trim() : "";
    const risk = typeof params.risk === "string" ? params.risk.trim() : "";
    const riskPrefix = risk === "high" ? "高危操作 · " : "页面写操作 · ";
    return targetLabel
      ? `${riskPrefix}准备点击「${targetLabel}」，确认后继续执行。`
      : `${riskPrefix}需你确认后才会继续点击页面元素。`;
  }
  return "";
}

function handleConfirmActionCard(messageId: string, actionId: string) {
  void panel.confirmActionCard?.(messageId, actionId);
}

function handleDismissActionCard(messageId: string, actionId: string) {
  panel.dismissActionCard?.(messageId, actionId);
}

function effectiveMessageArticleId(index: number): string {
  const msg = messages.value[index];
  if (!msg) return "";
  if (msg.articleId?.trim()) return msg.articleId.trim();
  if (msg.role === "assistant" && index > 0 && messages.value[index - 1]?.role === "user") {
    return messages.value[index - 1]?.articleId?.trim() || "";
  }
  return "";
}

function articleDividerLabel(index: number): string {
  const msg = messages.value[index];
  const currentId = msg?.articleId?.trim() || "";
  if (!currentId) return "";
  const prevId = index > 0 ? effectiveMessageArticleId(index - 1) : "";
  if (currentId === prevId) return "";
  return `正在阅读：《${msg?.articleTitle?.trim() || currentId}》`;
}

const assistantName = computed(() => brandAiName(props.aiInfo?.nickname));
const glyphUrl = brandAssetUrl("/", "flat");
const markdownExtraStyleHrefs = [katexCssUrl];

const hydrated = ref(false);
const viewport = ref({ width: 0, height: 0 });
const threadRef = ref<HTMLElement | null>(null);

const isMobile = computed(() => viewport.value.width > 0 && viewport.value.width <= 640);
const desktopBottomOffset = computed(() => {
  const extraBottom = props.avoidBottomBar ? JELLY_WRITE_BOTTOM_OFFSET : 0;
  return JELLY_VIEWPORT_MARGIN + extraBottom + JELLY_LAUNCHER_SIZE;
});

const { resolvedSize, resizing, startResize, resetSize } = useJellyPanelResize({
  viewport,
  isMobile,
  bottomOffset: desktopBottomOffset,
});

function syncViewport() {
  if (typeof window === "undefined") return;
  viewport.value = { width: window.innerWidth, height: window.innerHeight };
}

function syncTextareaHeight() {
  const el = composerRef.value;
  if (!el) return;
  el.style.height = "auto";
  const nextHeight = Math.min(132, Math.max(44, el.scrollHeight));
  el.style.height = `${nextHeight}px`;
}

function handlePanelEscape() {
  if (openPopover.value !== null) {
    closePopover();
    return;
  }
  closePanel();
}

function handleDocumentPointerDown(event: PointerEvent) {
  if (openPopover.value === null) return;
  const target = event.target instanceof Node ? event.target : null;
  if (target && composerAreaRef.value?.contains(target)) return;
  closePopover();
}

const panelStyle = computed(() => {
  if (isMobile.value) {
    return {
      left: "0",
      right: "0",
      bottom: "0",
      width: "100%",
      transformOrigin: "50% 100%",
    };
  }

  return {
    right: `${JELLY_VIEWPORT_MARGIN}px`,
    bottom: `${desktopBottomOffset.value}px`,
    width: `${resolvedSize.value.width}px`,
    height: `${resolvedSize.value.height}px`,
    transformOrigin: "100% 100%",
  };
});

const panelMotion = computed(() => {
  const duration = motionSeconds(props.assistant.isReducedMotion.value ? 0 : MOTION_DURATIONS_MS.base);
  if (isMobile.value) {
    return {
      initial: { opacity: 0, y: 24 },
      animate: { opacity: 1, y: 0 },
      exit: { opacity: 0, y: 16 },
      transition: { duration, ease: MOTION_EASE },
    };
  }
  return {
    initial: { opacity: 0, scale: 0.94, y: 14 },
    animate: { opacity: 1, scale: 1, y: 0 },
    exit: { opacity: 0, scale: 0.94, y: 10 },
    transition: { duration, ease: MOTION_EASE },
  };
});

async function scrollToBottom() {
  await nextTick();
  const thread = threadRef.value;
  if (thread) {
    thread.scrollTop = thread.scrollHeight;
  }
}

watch(
  () => (messages.value.length ? messages.value[messages.value.length - 1]?.content.length ?? 0 : 0),
  () => {
    void scrollToBottom();
  },
);

watch(draft, () => {
  void nextTick(() => syncTextareaHeight());
});

watch(isOpen, (open) => {
  if (!open) {
    closePopover();
    activeTooltip.value = null;
    return;
  }
  void nextTick(() => {
    syncTextareaHeight();
    composerRef.value?.focus();
  });
});

watch(selectedText, (next, prev) => {
  if (next && next !== prev && isOpen.value) {
    void nextTick(() => composerRef.value?.focus());
  }
});

onMounted(() => {
  hydrated.value = true;
  syncViewport();
  window.addEventListener("resize", syncViewport);
  document.addEventListener("pointerdown", handleDocumentPointerDown);
  if (isOpen.value) {
    void nextTick(() => {
      syncTextareaHeight();
      composerRef.value?.focus();
    });
  }
});

onBeforeUnmount(() => {
  clearTooltipTimers();
  window.removeEventListener("resize", syncViewport);
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
});
</script>

<template>
  <AnimatePresence v-if="hydrated">
    <Motion
      v-if="isOpen"
      key="jelly-panel"
      class="jelly-panel glass-thick"
      :class="{
        'jelly-panel--mobile': isMobile,
        'jelly-panel--resizing': resizing,
      }"
      :style="panelStyle"
      :initial="panelMotion.initial"
      :animate="panelMotion.animate"
      :exit="panelMotion.exit"
      :transition="panelMotion.transition"
      role="dialog"
      aria-modal="false"
      aria-label="AI 助手对话面板"
      data-agent-ignore="true"
      data-page-agent-ignore="true"
      @keydown.esc="handlePanelEscape()"
      @pointermove="handlePointerMove"
    >
      <!-- 桌面端 1:1 跟手调尺寸把手（左边调宽、顶边调高、左上角斜向同时调宽高，双击恢复默认） -->
      <template v-if="!isMobile">
        <div
          class="jelly-panel__resize-edge jelly-panel__resize-edge--left"
          data-role="jelly-resize-left"
          aria-hidden="true"
          @pointerdown="startResize('w', $event)"
        />
        <div
          class="jelly-panel__resize-edge jelly-panel__resize-edge--top"
          data-role="jelly-resize-top"
          aria-hidden="true"
          @pointerdown="startResize('n', $event)"
        />
        <button
          type="button"
          class="jelly-panel__resize-corner"
          data-role="jelly-resize-corner"
          aria-label="拖拽调整面板大小，双击恢复默认尺寸"
          title="拖拽调整大小（双击恢复默认）"
          @pointerdown="startResize('nw', $event)"
          @dblclick.stop="resetSize()"
        >
          <span class="jelly-panel__resize-grip" aria-hidden="true" />
        </button>
      </template>

      <!-- 极简单行顶栏：去除冗余欢迎语，右侧收拢为单图标按钮 + 悬浮提示 -->
      <header class="jelly-panel__head">
        <div class="jelly-panel__brand">
          <img class="jelly-panel__glyph" :src="glyphUrl" alt="" aria-hidden="true" width="22" height="22">
          <span class="jelly-panel__title">{{ assistantName }}</span>
          <span v-if="isArticleScope" class="jelly-panel__scope-badge">本文伴读</span>
        </div>
        <div class="jelly-panel__tools">
          <div class="jelly-tip-wrap">
            <button
              type="button"
              class="jelly-icon-btn jelly-panel__clear"
              aria-label="新对话"
              :disabled="!messages.length && !pending"
              @click="clear()"
              @pointerenter="showTooltip('clear')"
              @pointerleave="hideTooltip('clear')"
              @focus="showTooltip('clear')"
              @blur="hideTooltip('clear')"
            >
              <IconMessagePlus :size="17" aria-hidden="true" />
            </button>
            <Transition name="jelly-tip">
              <span v-if="activeTooltip === 'clear'" class="jelly-tip jelly-tip--below" role="tooltip">
                新对话
              </span>
            </Transition>
          </div>

          <div class="jelly-tip-wrap">
            <button
              type="button"
              class="jelly-icon-btn jelly-panel__close"
              aria-label="关闭 AI 面板"
              @click="closePanel()"
              @pointerenter="showTooltip('close')"
              @pointerleave="hideTooltip('close')"
              @focus="showTooltip('close')"
              @blur="hideTooltip('close')"
            >
              <IconX :size="18" aria-hidden="true" />
            </button>
            <Transition name="jelly-tip">
              <span v-if="activeTooltip === 'close'" class="jelly-tip jelly-tip--below jelly-tip--right" role="tooltip">
                关闭
              </span>
            </Transition>
          </div>
        </div>
      </header>

      <!-- 对话阅读流：AI 回复去外框直排版，减少嵌套压抑感，久读不累眼 -->
      <div ref="threadRef" class="jelly-panel__thread" role="log" aria-live="polite">
        <template v-if="messages.length">
          <template v-for="(message, index) in messages" :key="message.id">
            <div v-if="articleDividerLabel(index)" class="jelly-panel__article-divider" role="separator">
              <span class="jelly-panel__article-divider-text">{{ articleDividerLabel(index) }}</span>
            </div>
            <article
              class="jelly-panel__message"
              :class="{
                'jelly-panel__message--user': message.role === 'user',
                'jelly-panel__message--assistant': message.role === 'assistant',
                'jelly-panel__message--error': message.errorKind,
              }"
            >
              <div v-if="message.role === 'user'" class="jelly-panel__bubble jelly-panel__bubble--user">
                {{ message.content }}
              </div>
              <div v-else class="jelly-panel__prose">
                <span v-if="message.streaming && !message.content" class="jelly-panel__thinking">
                  正在思考…
                </span>
                <MarkdownRenderSurface
                  v-else-if="message.content"
                  :source="message.content"
                  :extra-style-hrefs="markdownExtraStyleHrefs"
                  article-class="jelly-panel__markdown markdown-body"
                />

                <!-- 已执行 / 已取消的确认操作在消息末尾留一行极简安静回执 -->
                <div
                  v-if="settledActionsOf(message.actions).length"
                  class="jelly-action-receipts"
                >
                  <div
                    v-for="card in settledActionsOf(message.actions)"
                    :key="card.actionId"
                    class="jelly-action-receipt"
                    :class="`jelly-action-receipt--${card.status}`"
                    :data-action-id="card.actionId"
                    :data-action-status="card.status"
                  >
                    <IconCheck
                      v-if="card.status === 'confirmed'"
                      :size="13"
                      aria-hidden="true"
                    />
                    <IconX
                      v-else
                      :size="13"
                      aria-hidden="true"
                    />
                    <span class="jelly-action-receipt__text">
                      {{ actionCardStatusLabel(card.status) }}：{{ card.label }}
                      <template v-if="card.resultText && card.status === 'confirmed'">
                        （{{ card.resultText }}）
                      </template>
                    </span>
                  </div>
                </div>

                <span v-if="message.streaming" class="jelly-panel__caret" aria-hidden="true" />
                <span v-if="message.stopped" class="jelly-panel__stopped">已停止</span>
                <div v-if="message.expired" class="jelly-panel__expired">
                  <span class="jelly-panel__expired-hint">{{ JELLY_PANEL_ERROR_TEXTS.expired }}</span>
                  <button
                    v-if="message.retryPrompt"
                    type="button"
                    class="jelly-panel__retry"
                    :disabled="pending"
                    @click="retryExpired(message.id)"
                  >
                    重试
                  </button>
                </div>
              </div>
            </article>
          </template>
        </template>

        <!-- 安静克制的空态：居中标识 + 极简 3 条切入行 -->
        <div v-else-if="showEmptyState" class="jelly-panel__empty">
          <img class="jelly-panel__empty-glyph" :src="glyphUrl" alt="" aria-hidden="true" width="32" height="32">
          <p class="jelly-panel__empty-hint">
            {{ isArticleScope ? "针对当前文章，选一个切入点或直接提问" : "问文章、查站内资料，或开启左下角页面操作" }}
          </p>
          <div class="jelly-panel__chips">
            <button
              v-for="item in emptySuggestions"
              :key="item.key"
              type="button"
              class="jelly-panel__chip"
              :class="{ 'jelly-panel__chip--companion': item.kind === 'article' }"
              :disabled="item.kind === 'article' && quickActionDisabled"
              @click="item.kind === 'article' ? handleArticleQuickAction(item.action) : handleSelectQuestion(item.text)"
            >
              <span class="jelly-panel__chip-label">{{ item.label }}</span>
            </button>
          </div>
        </div>
      </div>

      <!-- 醒目确认操作停靠条：始终固定在对话框正上方，绝不埋进消息历史 -->
      <Transition name="jelly-dock">
        <div
          v-if="dockedActions.length"
          class="jelly-action-dock"
          data-role="jelly-action-dock"
          role="region"
          aria-label="待确认站内操作"
        >
          <section
            v-for="entry in dockedActions"
            :key="entry.card.actionId"
            class="jelly-action-card"
            :class="{
              [`jelly-action-card--${entry.card.status}`]: true,
              'jelly-action-card--high': isHighRiskAction(entry.card),
            }"
            :data-action-id="entry.card.actionId"
            :data-action-status="entry.card.status"
          >
            <div class="jelly-action-card__main">
              <span class="jelly-action-card__icon" aria-hidden="true">
                <IconAlertTriangle v-if="isHighRiskAction(entry.card)" :size="16" />
                <IconShieldCheck v-else :size="16" />
              </span>
              <div class="jelly-action-card__body">
                <div class="jelly-action-card__head">
                  <span class="jelly-action-card__title">{{ entry.card.label }}</span>
                  <span class="jelly-action-card__status">{{ actionCardStatusLabel(entry.card.status) }}</span>
                </div>
                <p v-if="actionCardDetail(entry.card)" class="jelly-action-card__detail">
                  {{ actionCardDetail(entry.card) }}
                </p>
                <p v-if="entry.card.errorMessage" class="jelly-action-card__error" role="alert">
                  {{ entry.card.errorMessage }}
                </p>
              </div>
            </div>
            <div class="jelly-action-card__footer">
              <button
                type="button"
                class="jelly-action-card__dismiss"
                :disabled="entry.card.status === 'running'"
                @click="handleDismissActionCard(entry.messageId, entry.card.actionId)"
              >
                取消
              </button>
              <button
                type="button"
                class="jelly-action-card__confirm"
                :disabled="entry.card.status === 'running'"
                @click="handleConfirmActionCard(entry.messageId, entry.card.actionId)"
              >
                {{
                  entry.card.status === "running"
                    ? "执行中…"
                    : entry.card.status === "failed"
                      ? "重试执行"
                      : "确认执行"
                }}
              </button>
            </div>
          </section>
        </div>
      </Transition>

      <!-- 一体化复合输入框：单图标建议菜单 + 页面操作权限菜单 + 同位发送/停止圆钮 -->
      <div ref="composerAreaRef" class="jelly-panel__composer">
        <p v-if="remoteGenerating" class="jelly-panel__remote-lock" role="status">
          {{ JELLY_PANEL_REMOTE_LOCK_TEXT }}
        </p>

        <!-- 上拉弹出菜单：锚定在左下角触发器上方 -->
        <Transition name="jelly-popover">
          <div
            v-if="openPopover === 'suggestions'"
            class="jelly-popover jelly-popover--suggestions"
            data-role="jelly-suggestions-menu"
            role="menu"
            aria-label="快捷操作与提问建议"
          >
            <template v-if="isArticleScope">
              <div class="jelly-popover__group-label">本文伴读</div>
              <button
                v-for="action in articleQuickActions"
                :key="action.intentHint"
                type="button"
                class="jelly-popover__item"
                role="menuitem"
                :disabled="quickActionDisabled"
                @click="handleArticleQuickAction(action)"
              >
                {{ action.label }}
              </button>
              <div class="jelly-popover__divider" role="separator" />
              <div class="jelly-popover__group-label">站内提问</div>
            </template>
            <template v-else>
              <div class="jelly-popover__group-label">快捷提问</div>
            </template>
            <button
              v-for="question in quickQuestions"
              :key="question"
              type="button"
              class="jelly-popover__item"
              role="menuitem"
              @click="handleSelectQuestion(question)"
            >
              {{ question }}
            </button>
          </div>
        </Transition>

        <Transition name="jelly-popover">
          <div
            v-if="openPopover === 'dom' && domAgentAllowed"
            class="jelly-popover jelly-popover--dom"
            data-role="jelly-dom-menu"
            role="dialog"
            aria-label="页面操作权限设置"
          >
            <div class="jelly-dom-menu__row">
              <div class="jelly-dom-menu__meta">
                <span class="jelly-dom-menu__title">页面操作权限</span>
                <span class="jelly-dom-menu__tier">
                  <IconLock v-if="isForbiddenDomPage" :size="11" aria-hidden="true" />
                  {{ domTierLabel }}
                </span>
              </div>
              <button
                type="button"
                class="jelly-switch"
                :class="{ 'jelly-switch--checked': domModeEnabled }"
                role="switch"
                data-role="jelly-dom-switch"
                :aria-checked="domModeEnabled"
                aria-label="允许页面操作"
                :disabled="!canToggleDomMode"
                @click="handleToggleDomMode"
              >
                <span class="jelly-switch__thumb" aria-hidden="true" />
              </button>
            </div>
            <p class="jelly-dom-menu__desc">{{ domPermissionDescription }}</p>
          </div>
        </Transition>

        <div class="jelly-composer-box">
          <div v-if="selectedText" class="jelly-panel__quote-pill" role="region" aria-label="已引用文章选区">
            <div class="jelly-panel__quote-body">
              <span class="jelly-panel__quote-label">已引用划选内容</span>
              <p class="jelly-panel__quote-text">{{ selectedText }}</p>
            </div>
            <button
              type="button"
              class="jelly-panel__quote-clear"
              aria-label="移除引用片段"
              @click="handleClearSelectedText()"
            >
              <IconX :size="14" aria-hidden="true" />
            </button>
          </div>

          <textarea
            ref="composerRef"
            v-model="draft"
            class="jelly-panel__input"
            rows="2"
            name="jelly-ai-draft"
            autocomplete="off"
            aria-label="向 AI 助手提问"
            :disabled="remoteGenerating"
            :placeholder="
              !isAvailable
                ? 'AI 暂时不可用'
                : remoteGenerating
                  ? JELLY_PANEL_REMOTE_LOCK_TEXT
                  : selectedText
                    ? '围绕引用片段提问…'
                    : isArticleScope
                      ? '围绕当前文章提问…（Enter 发送）'
                      : '问点什么…（Enter 发送，Shift + Enter 换行）'
            "
            @keydown="handleComposerKeydown"
          />

          <div class="jelly-composer-bar">
            <div class="jelly-composer-bar__left">
              <!-- 单图标按钮 1：操作建议菜单 -->
              <div class="jelly-tip-wrap">
                <button
                  type="button"
                  class="jelly-icon-btn jelly-icon-btn--tool"
                  :class="{ 'jelly-icon-btn--active': openPopover === 'suggestions' }"
                  data-role="jelly-suggestions-trigger"
                  aria-label="快捷建议"
                  aria-haspopup="menu"
                  :aria-expanded="openPopover === 'suggestions'"
                  @click="togglePopover('suggestions')"
                  @pointerenter="showTooltip('suggestions')"
                  @pointerleave="hideTooltip('suggestions')"
                  @focus="showTooltip('suggestions')"
                  @blur="hideTooltip('suggestions')"
                >
                  <IconSparkles :size="17" aria-hidden="true" />
                </button>
                <Transition name="jelly-tip">
                  <span v-if="activeTooltip === 'suggestions'" class="jelly-tip jelly-tip--above jelly-tip--left" role="tooltip">
                    快捷建议
                  </span>
                </Transition>
              </div>

              <!-- 单图标按钮 2：页面操作权限菜单（同一行） -->
              <div v-if="domAgentAllowed" class="jelly-tip-wrap">
                <button
                  type="button"
                  class="jelly-icon-btn jelly-icon-btn--tool"
                  :class="{
                    'jelly-icon-btn--active': openPopover === 'dom',
                    'jelly-icon-btn--dom-on': domModeEnabled,
                  }"
                  data-role="jelly-dom-toggle"
                  :aria-label="domTriggerTooltip"
                  aria-haspopup="dialog"
                  :aria-expanded="openPopover === 'dom'"
                  :aria-pressed="domModeEnabled"
                  @click="togglePopover('dom')"
                  @pointerenter="showTooltip('dom')"
                  @pointerleave="hideTooltip('dom')"
                  @focus="showTooltip('dom')"
                  @blur="hideTooltip('dom')"
                >
                  <IconPointer :size="17" aria-hidden="true" />
                  <span v-if="domModeEnabled" class="jelly-dom-indicator" aria-hidden="true" />
                </button>
                <Transition name="jelly-tip">
                  <span v-if="activeTooltip === 'dom'" class="jelly-tip jelly-tip--above jelly-tip--left" role="tooltip">
                    {{ domTriggerTooltip }}
                  </span>
                </Transition>
              </div>
            </div>

            <div class="jelly-composer-bar__right">
              <div class="jelly-tip-wrap">
                <Transition name="jelly-action-swap" mode="out-in">
                  <button
                    v-if="pending"
                    key="stop"
                    type="button"
                    class="jelly-submit-btn jelly-panel__stop"
                    aria-label="停止回答"
                    @click="stop()"
                    @pointerenter="showTooltip('submit')"
                    @pointerleave="hideTooltip('submit')"
                    @focus="showTooltip('submit')"
                    @blur="hideTooltip('submit')"
                  >
                    <IconPlayerStopFilled :size="14" aria-hidden="true" />
                  </button>
                  <button
                    v-else
                    key="send"
                    type="button"
                    class="jelly-submit-btn jelly-panel__send"
                    aria-label="发送"
                    :disabled="!canSend"
                    @click="send()"
                    @pointerenter="showTooltip('submit')"
                    @pointerleave="hideTooltip('submit')"
                    @focus="showTooltip('submit')"
                    @blur="hideTooltip('submit')"
                  >
                    <IconArrowUp :size="16" aria-hidden="true" />
                  </button>
                </Transition>
                <Transition name="jelly-tip">
                  <span v-if="activeTooltip === 'submit'" class="jelly-tip jelly-tip--above jelly-tip--right" role="tooltip">
                    {{ pending ? "停止回答" : "发送（Enter）" }}
                  </span>
                </Transition>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Motion>
  </AnimatePresence>
</template>

<style scoped>
/* 全组件零裸色值：100% 消费 tokens.css 语义层，明暗自适应且过 check:design-tokens 门禁。 */
.jelly-panel {
  position: fixed;
  /* 严格高于 SimulatorMask(2147483641) 与文章栏侧边页签(60)：虚拟光标遮罩显示时，
     用户仍可随时点击「停止回答」与停靠区「确认执行」，且在 800px 窄文章页不被侧栏遮挡。 */
  z-index: 2147483645;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-radius: var(--radius-xl);
  color: var(--color-ink);
  font-family: var(--font-sans);
}

.jelly-panel:not(.jelly-panel--mobile) {
  max-height: calc(100dvh - var(--site-header-height) - 96px);
}

.jelly-panel--resizing {
  user-select: none;
  -webkit-user-select: none;
  transition: none !important;
}

.jelly-panel--mobile {
  height: 78vh;
  height: 78dvh;
  border-left: 0;
  border-right: 0;
  border-bottom: 0;
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 0;
}

/* ---- 桌面端 1:1 拖拽调整大小把手 ---- */
.jelly-panel__resize-edge {
  position: absolute;
  z-index: 8;
  touch-action: none;
}

.jelly-panel__resize-edge--left {
  top: 18px;
  bottom: 18px;
  left: 0;
  width: 6px;
  cursor: ew-resize;
}

.jelly-panel__resize-edge--top {
  top: 0;
  left: 18px;
  right: 18px;
  height: 6px;
  cursor: ns-resize;
}

.jelly-panel__resize-corner {
  position: absolute;
  top: 0;
  left: 0;
  z-index: 9;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-top-left-radius: var(--radius-xl);
  background: transparent;
  cursor: nwse-resize;
  touch-action: none;
}

.jelly-panel__resize-grip {
  width: 8px;
  height: 8px;
  border-top: 1.5px solid var(--color-ink-faint);
  border-left: 1.5px solid var(--color-ink-faint);
  opacity: 0.4;
  transform: translate(2px, 2px);
  transition:
    opacity var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__resize-corner:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

/* ---- 极简单行顶栏 ---- */
.jelly-panel__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 48px;
  padding: 8px 14px 8px 18px;
  border-bottom: 1px solid var(--color-line-faint);
}

.jelly-panel__brand {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.jelly-panel__glyph {
  display: block;
  flex-shrink: 0;
}

.jelly-panel__title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 14px;
  font-weight: 650;
  letter-spacing: var(--type-tracking-dense);
}

.jelly-panel__scope-badge {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
  border-radius: var(--radius-pill);
  padding: 2px 8px;
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.35;
}

.jelly-panel__tools {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

/* ---- 统一单图标按钮 + 隐形 44px 触控扩展热区 + 悬浮 Tooltip ---- */
.jelly-tip-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.jelly-icon-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-ink-muted);
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-icon-btn::after {
  content: "";
  position: absolute;
  inset: -6px;
}

.jelly-icon-btn:disabled {
  cursor: not-allowed;
  opacity: 0.4;
}

.jelly-icon-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 1px;
}

.jelly-icon-btn--active {
  background: var(--color-bg-subtle);
  color: var(--color-ink);
}

.jelly-icon-btn--dom-on {
  background: var(--color-bg-subtle);
  color: var(--color-ink);
}

.jelly-dom-indicator {
  position: absolute;
  top: 5px;
  right: 5px;
  width: 6px;
  height: 6px;
  border-radius: var(--radius-pill);
  background: var(--color-danger);
}

.jelly-tip {
  position: absolute;
  z-index: 20;
  pointer-events: none;
  white-space: nowrap;
  border-radius: var(--radius-sm);
  padding: 4px 8px;
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-size: 11px;
  font-weight: 500;
  line-height: 1.35;
  box-shadow: var(--shadow-card);
}

.jelly-tip--below {
  top: calc(100% + 6px);
  left: 50%;
  transform: translateX(-50%);
}

.jelly-tip--above {
  bottom: calc(100% + 8px);
  left: 50%;
  transform: translateX(-50%);
}

.jelly-tip--left {
  left: 0;
  transform: none;
}

.jelly-tip--right {
  left: auto;
  right: 0;
  transform: none;
}

.jelly-tip-enter-active,
.jelly-tip-leave-active {
  transition: opacity var(--motion-fast) var(--motion-ease);
}

.jelly-tip-enter-from,
.jelly-tip-leave-to {
  opacity: 0;
}

/* ---- 对话阅读流（无外框编辑排版，舒适不累眼） ---- */
.jelly-panel__thread {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 18px 18px 20px;
  display: flex;
  flex-direction: column;
  gap: 18px;
  scrollbar-width: thin;
  scrollbar-color: var(--color-line-strong) transparent;
}

.jelly-panel__thread::-webkit-scrollbar {
  width: 6px;
}

.jelly-panel__thread::-webkit-scrollbar-track {
  background: transparent;
}

.jelly-panel__thread::-webkit-scrollbar-thumb {
  border-radius: var(--radius-pill);
  background: var(--color-line-strong);
}

.jelly-panel__article-divider {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 2px 0;
  color: var(--color-ink-faint);
  font-size: 11px;
  line-height: 1.4;
}

.jelly-panel__article-divider::before,
.jelly-panel__article-divider::after {
  content: "";
  flex: 1;
  height: 1px;
  background: var(--color-line-faint);
}

.jelly-panel__article-divider-text {
  max-width: 78%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.jelly-panel__message {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.jelly-panel__message--user {
  align-items: flex-end;
}

.jelly-panel__bubble--user {
  max-width: 82%;
  min-width: 0;
  padding: 10px 14px;
  border: 0;
  border-radius: var(--radius-lg);
  background: var(--color-bg-subtle);
  color: var(--color-ink);
  font-size: 13.5px;
  line-height: 1.65;
  white-space: pre-wrap;
  word-break: break-word;
}

.jelly-panel__prose {
  max-width: 100%;
  min-width: 0;
  padding: 2px 2px;
  color: var(--color-ink);
  font-size: 13.5px;
  line-height: 1.72;
  overflow-x: hidden;
}

.jelly-panel__message--error .jelly-panel__prose {
  border-left: 3px solid var(--color-danger);
  border-radius: var(--radius-sm);
  padding: 10px 12px;
  background: var(--color-danger-soft);
  color: var(--color-danger-ink);
}

.jelly-panel__thinking {
  color: var(--color-ink-muted);
  font-size: 13px;
}

.jelly-panel__caret {
  display: inline-block;
  width: 7px;
  height: 14px;
  margin-left: 2px;
  vertical-align: text-bottom;
  background: var(--color-ink-muted);
  animation: jelly-caret-blink 1s steps(2, start) infinite;
}

@keyframes jelly-caret-blink {
  50% {
    opacity: 0;
  }
}

.jelly-panel__stopped {
  display: inline-block;
  margin-top: 6px;
  color: var(--color-ink-faint);
  font-size: 11px;
  letter-spacing: 0.04em;
}

.jelly-panel__expired {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed var(--color-line);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.jelly-panel__expired-hint {
  color: var(--color-ink-muted);
  font-size: 11.5px;
  line-height: 1.45;
}

.jelly-panel__retry {
  flex-shrink: 0;
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-sm);
  padding: 4px 10px;
  background: var(--color-surface);
  color: var(--color-ink);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
}

.jelly-panel__retry:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

/* ---- 已完结操作的极简回执行 ---- */
.jelly-action-receipts {
  margin-top: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.jelly-action-receipt {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--color-ink-muted);
  font-size: 11.5px;
  line-height: 1.45;
}

.jelly-action-receipt--dismissed {
  color: var(--color-ink-faint);
}

.jelly-action-receipt__text {
  min-width: 0;
  word-break: break-word;
}

/* ---- 安静克制的空态 ---- */
.jelly-panel__empty {
  margin: auto 0;
  padding: 18px 8px;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.jelly-panel__empty-glyph {
  display: block;
  margin-bottom: 10px;
  opacity: 0.92;
}

.jelly-panel__empty-hint {
  margin: 0 0 18px;
  color: var(--color-ink-muted);
  font-size: 12.5px;
  line-height: 1.5;
}

.jelly-panel__chips {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.jelly-panel__chip {
  width: 100%;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  padding: 9px 12px;
  background: var(--color-surface-raised);
  color: var(--color-ink);
  font-size: 12.5px;
  line-height: 1.45;
  text-align: left;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__chip:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

/* ---- 醒目确认操作停靠条（固定在输入框正上方） ---- */
.jelly-action-dock {
  flex-shrink: 0;
  padding: 10px 14px 4px;
  border-top: 1px solid var(--color-line);
  background: var(--color-surface);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.jelly-dock-enter-active {
  transition:
    transform var(--motion-base) var(--motion-ease),
    opacity var(--motion-base) var(--motion-ease);
}

.jelly-dock-leave-active {
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-dock-enter-from,
.jelly-dock-leave-to {
  opacity: 0;
  transform: translateY(8px) scale(0.98);
}

.jelly-action-card {
  border: 1px solid var(--color-line-strong);
  border-left: 3px solid var(--color-ink);
  border-radius: var(--radius-md);
  padding: 10px 12px;
  background: var(--color-surface-raised);
  display: flex;
  flex-direction: column;
  gap: 8px;
  box-shadow: var(--shadow-card);
}

.jelly-action-card--high,
.jelly-action-card--failed {
  border-color: var(--color-danger-line);
  border-left-color: var(--color-danger);
  background: var(--color-danger-soft);
}

.jelly-action-card__main {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}

.jelly-action-card__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  margin-top: 1px;
  color: var(--color-ink);
}

.jelly-action-card--high .jelly-action-card__icon,
.jelly-action-card--failed .jelly-action-card__icon {
  color: var(--color-danger-ink);
}

.jelly-action-card__body {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.jelly-action-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.jelly-action-card__title {
  color: var(--color-ink);
  font-size: 12.5px;
  font-weight: 650;
  line-height: 1.4;
  word-break: break-word;
}

.jelly-action-card__status {
  flex-shrink: 0;
  border-radius: var(--radius-pill);
  padding: 1px 7px;
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1.4;
}

.jelly-action-card--failed .jelly-action-card__status {
  color: var(--color-danger-ink);
}

.jelly-action-card__detail {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 11.5px;
  line-height: 1.45;
  white-space: pre-wrap;
  word-break: break-word;
}

.jelly-action-card__error {
  margin: 0;
  color: var(--color-danger-ink);
  font-size: 11.5px;
  font-weight: 500;
  line-height: 1.45;
}

.jelly-action-card__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.jelly-action-card__confirm {
  border: 1px solid var(--color-ink);
  border-radius: var(--radius-sm);
  padding: 5px 12px;
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-action-card__dismiss {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  padding: 5px 10px;
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 12px;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-action-card__confirm:disabled,
.jelly-action-card__dismiss:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

/* ---- 一体化复合输入区与左下锚定上拉菜单 ---- */
.jelly-panel__composer {
  position: relative;
  flex-shrink: 0;
  padding: 10px 14px 14px;
  background: var(--color-surface);
}

.jelly-panel__remote-lock {
  margin: 0 0 8px;
  color: var(--color-ink-muted);
  font-size: 11.5px;
}

.jelly-popover {
  position: absolute;
  bottom: calc(100% + 4px);
  left: 14px;
  z-index: 16;
  width: min(292px, calc(100% - 28px));
  max-height: 280px;
  overflow-y: auto;
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-md);
  padding: 6px;
  background: var(--color-surface-raised);
  box-shadow: var(--shadow-glass-thin);
  transform-origin: bottom left;
}

.jelly-popover--dom {
  padding: 12px 13px;
}

.jelly-popover-enter-active {
  transition:
    transform 160ms var(--motion-ease),
    opacity 160ms var(--motion-ease);
}

.jelly-popover-leave-active {
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-popover-enter-from,
.jelly-popover-leave-to {
  opacity: 0;
  transform: translateY(6px) scale(0.95);
}

.jelly-popover__group-label {
  padding: 4px 8px 3px;
  color: var(--color-ink-faint);
  font-size: 11px;
  font-weight: 600;
}

.jelly-popover__item {
  display: block;
  width: 100%;
  border: 0;
  border-radius: var(--radius-sm);
  padding: 7px 9px;
  background: transparent;
  color: var(--color-ink);
  font-size: 12.5px;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-popover__item:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.jelly-popover__divider {
  height: 1px;
  margin: 5px 6px;
  background: var(--color-line-faint);
}

.jelly-dom-menu__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.jelly-dom-menu__meta {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.jelly-dom-menu__title {
  color: var(--color-ink);
  font-size: 13px;
  font-weight: 650;
}

.jelly-dom-menu__tier {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  border-radius: var(--radius-pill);
  padding: 1px 7px;
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 10.5px;
  font-weight: 600;
}

.jelly-dom-menu__desc {
  margin: 8px 0 0;
  color: var(--color-ink-muted);
  font-size: 11.5px;
  line-height: 1.5;
}

.jelly-switch {
  position: relative;
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
  width: 38px;
  height: 22px;
  padding: 2px;
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-pill);
  background: var(--color-bg-subtle);
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease);
}

.jelly-switch--checked {
  border-color: var(--color-ink);
  background: var(--color-ink);
}

.jelly-switch:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.jelly-switch__thumb {
  width: 16px;
  height: 16px;
  border-radius: var(--radius-pill);
  background: var(--color-surface-raised);
  transform: translateX(0);
  transition: transform var(--motion-fast) var(--motion-ease);
}

.jelly-switch--checked .jelly-switch__thumb {
  background: var(--color-on-strong);
  transform: translateX(16px);
}

.jelly-composer-box {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  padding: 8px 10px 8px 12px;
  background: var(--color-surface-raised);
  display: flex;
  flex-direction: column;
  gap: 6px;
  transition: border-color var(--motion-fast) var(--motion-ease);
}

.jelly-composer-box:focus-within {
  border-color: var(--color-line-strong);
}

.jelly-panel__quote-pill {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  border-left: 2px solid var(--color-ink-muted);
  border-radius: var(--radius-sm);
  padding: 5px 8px;
  background: var(--color-bg-subtle);
}

.jelly-panel__quote-body {
  min-width: 0;
  flex: 1;
}

.jelly-panel__quote-label {
  display: block;
  margin-bottom: 1px;
  color: var(--color-ink-faint);
  font-size: 10.5px;
  font-weight: 600;
}

.jelly-panel__quote-text {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 12px;
  line-height: 1.4;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

.jelly-panel__quote-clear {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-ink-muted);
  cursor: pointer;
}

.jelly-panel__input {
  display: block;
  width: 100%;
  min-height: 44px;
  max-height: 132px;
  box-sizing: border-box;
  resize: none;
  border: 0;
  padding: 2px 2px 0;
  background: transparent;
  color: var(--color-ink);
  font: inherit;
  font-size: 13.5px;
  line-height: 1.55;
}

.jelly-panel__input:focus {
  outline: none;
}

.jelly-panel__input::placeholder {
  color: var(--color-ink-faint);
}

.jelly-composer-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.jelly-composer-bar__left,
.jelly-composer-bar__right {
  display: flex;
  align-items: center;
  gap: 4px;
}

.jelly-submit-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-pill);
  background: var(--color-ink);
  color: var(--color-on-strong);
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-submit-btn::after {
  content: "";
  position: absolute;
  inset: -6px;
}

.jelly-submit-btn:disabled {
  cursor: not-allowed;
  opacity: 0.35;
}

.jelly-submit-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.jelly-action-swap-enter-active,
.jelly-action-swap-leave-active {
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-action-swap-enter-from,
.jelly-action-swap-leave-to {
  opacity: 0;
  transform: scale(0.88);
}

/* ---- 即时按压反馈（pointer-down）与桌面 hover 门禁 ---- */
.jelly-icon-btn:not(:disabled):active,
.jelly-submit-btn:not(:disabled):active {
  transform: scale(0.94);
}

.jelly-panel__chip:not(:disabled):active,
.jelly-action-card__confirm:not(:disabled):active,
.jelly-action-card__dismiss:not(:disabled):active {
  transform: scale(0.97);
}

@media (hover: hover) and (pointer: fine) {
  .jelly-panel__thread::-webkit-scrollbar-thumb:hover {
    background: var(--color-ink-faint);
  }

  .jelly-panel__resize-corner:hover .jelly-panel__resize-grip {
    opacity: 0.9;
    border-color: var(--color-ink-muted);
  }

  .jelly-icon-btn:not(:disabled):hover {
    background-color: var(--color-hover-surface);
    color: var(--color-ink);
  }

  .jelly-icon-btn--dom-on:not(:disabled):hover {
    background-color: var(--color-hover-surface);
    color: var(--color-ink);
  }

  .jelly-panel__chip:not(:disabled):hover {
    border-color: var(--color-line-strong);
    background-color: var(--color-hover-surface);
  }

  .jelly-popover__item:not(:disabled):hover {
    background-color: var(--color-hover-surface);
  }

  .jelly-submit-btn:not(:disabled):hover {
    opacity: 0.88;
  }

  .jelly-action-card__dismiss:not(:disabled):hover {
    border-color: var(--color-line-strong);
    color: var(--color-ink);
  }

  .jelly-action-card__confirm:not(:disabled):hover {
    opacity: 0.9;
  }
}

/* 面板里的 Markdown 回答保持透明融入编辑纸面（明暗自适应无白块）。 */
:deep(.jelly-panel__markdown) {
  background: transparent;
  color: inherit;
  padding: 0;
  font-size: 13.5px;
  line-height: 1.72;
}

:deep(.jelly-panel__markdown pre) {
  overflow-x: auto;
}

@media (max-width: 860px) {
  .jelly-panel:not(.jelly-panel--mobile) {
    max-width: calc(100vw - 24px);
  }
}

@media (max-width: 640px) {
  .jelly-panel {
    border-left: 0;
    border-right: 0;
    border-bottom: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .jelly-panel__caret {
    animation: none;
  }

  .jelly-dock-enter-from,
  .jelly-dock-leave-to,
  .jelly-popover-enter-from,
  .jelly-popover-leave-to,
  .jelly-action-swap-enter-from,
  .jelly-action-swap-leave-to {
    transform: none;
  }

  .jelly-icon-btn:not(:disabled):active,
  .jelly-submit-btn:not(:disabled):active,
  .jelly-panel__chip:not(:disabled):active,
  .jelly-action-card__confirm:not(:disabled):active,
  .jelly-action-card__dismiss:not(:disabled):active {
    transform: none;
  }
}
</style>
