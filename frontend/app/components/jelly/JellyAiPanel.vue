<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, unref, watch } from "vue";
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

// 捏捏张开的 AI 面板（票 #10）。
//
// 形态：桌面从右下角生长（transform-origin: 100% 100%，约 420px 宽，**非遮罩**，
// 可以一边读文章一边问）；手机是 78vh 底部抽屉。面板打开时，角色（#9 的 JellyLauncher）
// 被压成面板右下角的把手 —— 两者共享同一个 useJellyAssistant 实例，所以这里的开关
// 就是 `assistant.isOpen`，绝不另开一份 ref。
//
// 边界：真请求走既有 services/ai.ts（流式/6 轮历史/401 重试都在那层），本组件只负责
// 把 useJellyPanel 的状态渲染出来 + 把交互翻译成动作。
//
// SSR：AnimatePresence 的退场与 initial 内联会在没有 JS 时把内容藏掉（#3 报告的坑），
// 所以整块必须客户端挂载后才渲染（布局里还包了一层 ClientOnly 做双保险）。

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
// 面板是厚玻璃浮层：指针镜面高光走统一 composable（移动端 / 减少动态自动关闭）。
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
const domModeEnabled = computed(() => Boolean(panel.domModeEnabled?.value));
const isForbiddenDomPage = computed(() => Boolean(panel.isForbiddenDomPage?.value));
const canToggleDomMode = computed(() => Boolean(panel.canToggleDomMode?.value));
const domModeBadgeText = computed(() => {
  if (domAgentMode.value === "full") return "站长";
  if (domAgentMode.value === "readonly") return "只读";
  return "";
});
const domToggleTooltip = computed(() => {
  if (isForbiddenDomPage.value) {
    return "当前页面属于安全隔离禁区，禁止页面操作";
  }
  if (domAgentMode.value === "readonly") {
    return "开启后允许捏捏在当前页面执行只读导览、筛选与搜索预填（写/删除按钮已物理屏蔽）";
  }
  return "开启后允许捏捏辅助观察并操作当前页面（读/筛选自动执行，写/高危按钮需人工确认）";
});
const articleQuickActions = computed<readonly JellyArticleQuickAction[]>(
  () => panel.articleQuickActions ?? JELLY_ARTICLE_QUICK_ACTIONS,
);
const quickActionDisabled = computed(() => pending.value || remoteGenerating.value);

function handleToggleDomMode() {
  if (!canToggleDomMode.value) return;
  panel.toggleDomMode?.();
}

function handleArticleQuickAction(action: JellyArticleQuickAction) {
  if (quickActionDisabled.value) return;
  if (panel.sendQuickAction) {
    void panel.sendQuickAction(action);
    return;
  }
  void send(action.prompt);
}

function handleClearSelectedText() {
  panel.clearSelectedText?.();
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
      ? `${riskPrefix}目标元素「${targetLabel}」，点击确认后才会执行。`
      : `${riskPrefix}需您明确确认后才会触发页面点击。`;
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
const assistantTagline = computed(
  () => props.aiInfo?.abstract || "问文章、问写法、问站内内容都可以；回答支持 Markdown。",
);
const glyphUrl = brandAssetUrl("/", "flat");
// Markdown 主题由 MarkdownRenderSurface 的 shadow root 内置（token 驱动，明暗自动跟随）；
// 不再加载 github-markdown-css 的外部 <link>，暗色下回答区域不会出现白块。
const markdownExtraStyleHrefs = [katexCssUrl];

// 客户端挂载守卫：AnimatePresence / 视口测量都只在浏览器里有意义。
const hydrated = ref(false);
const viewport = ref({ width: 0, height: 0 });
const threadRef = ref<HTMLElement | null>(null);
const composerRef = ref<HTMLTextAreaElement | null>(null);

const isMobile = computed(() => viewport.value.width > 0 && viewport.value.width <= 640);

function syncViewport() {
  if (typeof window === "undefined") return;
  viewport.value = { width: window.innerWidth, height: window.innerHeight };
}

/**
 * 面板定位：
 * - 桌面：右下角生长，右边 / 下边贴着**固定定位的角色**（同一组 CSS 常量：
 *   角色 right = 12px、bottom = 12px + 56px），左边界会被钳进视口；
 * - 手机：底部抽屉，不挤压正文，原点落在**底边中点**（`50% 100%`）——
 *   从底边升起来，而不是从右下角缩出来（票 424）。
 *
 * 角色不可拖拽、固定右下角，所以面板也不需要读任何坐标：位置与角色同源。
 */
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

  const vw = viewport.value.width || 1024;
  const vh = viewport.value.height || 768;
  const width = Math.min(420, vw - 24);
  const right = JELLY_VIEWPORT_MARGIN;
  // 面板底边落在角色上沿：角色本体（打开时压成把手）就是面板右下角的那一角，
  // 既不会盖住输入区，视觉上又是"面板从它身上长出来"；创作页同步叠加底栏避让偏移。
  const extraBottom = props.avoidBottomBar ? JELLY_WRITE_BOTTOM_OFFSET : 0;
  const bottom = JELLY_VIEWPORT_MARGIN + extraBottom + JELLY_LAUNCHER_SIZE;
  const maxHeight = Math.max(240, Math.min(640, vh - bottom - 8));

  return {
    right: `${right}px`,
    bottom: `${bottom}px`,
    width: `${width}px`,
    maxHeight: `${maxHeight}px`,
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
    initial: { opacity: 0, scale: 0.92, y: 16 },
    animate: { opacity: 1, scale: 1, y: 0 },
    exit: { opacity: 0, scale: 0.92, y: 12 },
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

watch(isOpen, (open) => {
  if (open) {
    void nextTick(() => composerRef.value?.focus());
  }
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
  if (isOpen.value) {
    void nextTick(() => composerRef.value?.focus());
  }
});

onBeforeUnmount(() => {
  window.removeEventListener("resize", syncViewport);
});
</script>

<template>
  <AnimatePresence v-if="hydrated">
    <Motion
      v-if="isOpen"
      key="jelly-panel"
      class="jelly-panel glass-thick"
      :class="{ 'jelly-panel--mobile': isMobile }"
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
      @keydown.esc="closePanel()"
      @pointermove="handlePointerMove"
    >
      <header class="jelly-panel__head">
        <img class="jelly-panel__glyph" :src="glyphUrl" alt="" aria-hidden="true" width="28" height="28">
        <div class="jelly-panel__title-block">
          <div class="jelly-panel__title-row">
            <div class="jelly-panel__title">{{ assistantName }}</div>
            <span v-if="isArticleScope" class="jelly-panel__scope-badge">本文伴读</span>
          </div>
          <p class="jelly-panel__tagline">{{ assistantTagline }}</p>
        </div>
        <div class="jelly-panel__tools">
          <button
            type="button"
            class="jelly-panel__clear"
            :disabled="!messages.length && !pending"
            @click="clear()"
          >
            新对话
          </button>
          <button type="button" class="jelly-panel__close" aria-label="关闭 AI 面板" @click="closePanel()">
            ×
          </button>
        </div>
      </header>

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
            <div v-else class="jelly-panel__bubble jelly-panel__bubble--assistant">
              <span v-if="message.streaming && !message.content" class="jelly-panel__thinking">
                正在整理回答…
              </span>
              <MarkdownRenderSurface
                v-else-if="message.content"
                :source="message.content"
                :extra-style-hrefs="markdownExtraStyleHrefs"
                article-class="jelly-panel__markdown markdown-body"
              />
              <div
                v-if="message.actions && message.actions.length"
                class="jelly-panel__action-cards"
                role="group"
                aria-label="待确认站内操作"
              >
                <section
                  v-for="card in message.actions"
                  :key="card.actionId"
                  class="jelly-action-card"
                  :class="`jelly-action-card--${card.status}`"
                  :data-action-id="card.actionId"
                  :data-action-status="card.status"
                >
                  <div class="jelly-action-card__head">
                    <span class="jelly-action-card__title">{{ card.label }}</span>
                    <span class="jelly-action-card__status">{{ actionCardStatusLabel(card.status) }}</span>
                  </div>
                  <p v-if="actionCardDetail(card)" class="jelly-action-card__detail">
                    {{ actionCardDetail(card) }}
                  </p>
                  <p v-if="card.resultText && card.status === 'confirmed'" class="jelly-action-card__result">
                    {{ card.resultText }}
                  </p>
                  <p v-if="card.errorMessage" class="jelly-action-card__error" role="alert">
                    {{ card.errorMessage }}
                  </p>
                  <div
                    v-if="card.status === 'pending' || card.status === 'failed' || card.status === 'running'"
                    class="jelly-action-card__footer"
                  >
                    <button
                      type="button"
                      class="jelly-action-card__confirm"
                      :disabled="card.status === 'running'"
                      @click="handleConfirmActionCard(message.id, card.actionId)"
                    >
                      {{
                        card.status === "running"
                          ? "执行中…"
                          : card.status === "failed"
                            ? "重试执行"
                            : "确认执行"
                      }}
                    </button>
                    <button
                      type="button"
                      class="jelly-action-card__dismiss"
                      :disabled="card.status === 'running'"
                      @click="handleDismissActionCard(message.id, card.actionId)"
                    >
                      取消
                    </button>
                  </div>
                </section>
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

        <div v-else-if="showEmptyState" class="jelly-panel__empty">
          <template v-if="isArticleScope">
            <p class="jelly-panel__empty-hint">针对当前文章，一键伴读：</p>
            <div class="jelly-panel__chips jelly-panel__chips--companion">
              <button
                v-for="action in articleQuickActions"
                :key="action.intentHint"
                type="button"
                class="jelly-panel__chip jelly-panel__chip--companion"
                :disabled="quickActionDisabled"
                @click="handleArticleQuickAction(action)"
              >
                {{ action.label }}
              </button>
            </div>
          </template>
          <template v-else>
            <p class="jelly-panel__empty-hint">可以这样问：</p>
            <div class="jelly-panel__chips">
              <button
                v-for="question in quickQuestions"
                :key="question"
                type="button"
                class="jelly-panel__chip"
                @click="fillDraft(question)"
              >
                {{ question }}
              </button>
            </div>
          </template>
        </div>
      </div>

      <div class="jelly-panel__composer">
        <p v-if="remoteGenerating" class="jelly-panel__remote-lock" role="status">
          {{ JELLY_PANEL_REMOTE_LOCK_TEXT }}
        </p>
        <div
          v-if="isArticleScope && !showEmptyState"
          class="jelly-panel__companion-bar"
          aria-label="本文伴读快捷入口"
        >
          <button
            v-for="action in articleQuickActions"
            :key="action.intentHint"
            type="button"
            class="jelly-panel__companion-pill"
            :disabled="quickActionDisabled"
            @click="handleArticleQuickAction(action)"
          >
            {{ action.label }}
          </button>
        </div>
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
            ×
          </button>
        </div>
        <textarea
          ref="composerRef"
          v-model="draft"
          class="jelly-panel__input"
          rows="3"
          name="jelly-ai-draft"
          autocomplete="off"
          aria-label="向 AI 助手提问"
          :disabled="remoteGenerating"
          :placeholder="
            !isAvailable
              ? 'AI 还开着小差，暂时不能提问'
              : remoteGenerating
                ? JELLY_PANEL_REMOTE_LOCK_TEXT
                : selectedText
                  ? '围绕引用片段提问…（Enter 发送，Shift + Enter 换行）'
                  : isArticleScope
                    ? '围绕当前文章自由追问…（Enter 发送，Shift + Enter 换行）'
                    : '问点什么…（Enter 发送，Shift + Enter 换行）'
          "
          @keydown="handleComposerKeydown"
        />
        <div class="jelly-panel__actions">
          <div class="jelly-panel__actions-left">
            <button
              v-if="domAgentAllowed"
              type="button"
              class="jelly-panel__dom-toggle"
              :class="{ 'jelly-panel__dom-toggle--active': domModeEnabled }"
              data-role="jelly-dom-toggle"
              :aria-pressed="domModeEnabled"
              :disabled="!canToggleDomMode"
              :title="domToggleTooltip"
              @click="handleToggleDomMode"
            >
              <span class="jelly-panel__dom-dot" aria-hidden="true" />
              <span>页面操作</span>
              <span v-if="domModeEnabled && domModeBadgeText" class="jelly-panel__dom-badge">
                {{ domModeBadgeText }}
              </span>
            </button>
          </div>
          <div class="jelly-panel__actions-right">
            <button v-if="pending" type="button" class="jelly-panel__stop" @click="stop()">停止回答</button>
            <button
              type="button"
              class="jelly-panel__send"
              :disabled="!canSend"
              @click="send()"
            >
              {{ pending ? "回答中…" : "发送" }}
            </button>
          </div>
        </div>
      </div>
    </Motion>
  </AnimatePresence>
</template>

<style scoped>
/* 颜色只用语义 token（check:design-tokens 会卡住裸色值）；圆角按阶梯取值（浮层 28）。 */
.jelly-panel {
  position: fixed;
  /* 严格高于 SimulatorMask(2147483641) 与文章栏侧边页签(60)：虚拟光标遮罩显示时，
     用户仍可随时点击「停止回答」与「确认执行」，且在 800px 窄文章页不被「文章栏」页签遮挡。 */
  z-index: 2147483645;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-radius: var(--radius-xl);
  color: var(--color-ink);
  font-family: var(--font-sans);
}

.jelly-panel--mobile {
  height: 78vh;
  height: 78dvh;
  border-left: 0;
  border-right: 0;
  border-bottom: 0;
}

.jelly-panel__head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--color-line);
}

.jelly-panel__glyph {
  display: block;
  flex-shrink: 0;
}

.jelly-panel__title-block {
  min-width: 0;
  flex: 1;
}

.jelly-panel__title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.jelly-panel__scope-badge {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-pill);
  padding: 1px 8px;
  background: var(--color-surface-raised);
  color: var(--color-ink-muted);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.5;
}

.jelly-panel__title {
  font-size: 15px;
  font-weight: 700;
  letter-spacing: var(--type-tracking-dense);
}

.jelly-panel__tagline {
  margin: 2px 0 0;
  color: var(--color-ink-muted);
  font-size: 12px;
  line-height: 1.5;
}

.jelly-panel__tools {
  display: flex;
  align-items: center;
  gap: 8px;
}

.jelly-panel__clear {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  padding: 5px 9px;
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 12px;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__clear:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.jelly-panel__close {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: 0;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 18px;
  line-height: 1;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__close::after {
  content: "";
  position: absolute;
  inset: -6px;
}

.jelly-panel__thread {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 12px;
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

@media (hover: hover) and (pointer: fine) {
  .jelly-panel__thread::-webkit-scrollbar-thumb:hover {
    background: var(--color-ink-faint);
  }
}

.jelly-panel__article-divider {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 4px 0;
  color: var(--color-ink-muted);
  font-size: 11px;
  line-height: 1.4;
}

.jelly-panel__article-divider::before,
.jelly-panel__article-divider::after {
  content: "";
  flex: 1;
  height: 1px;
  background: var(--color-line);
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

.jelly-panel__bubble {
  max-width: 88%;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface-raised);
  font-size: 13px;
  line-height: 1.7;
}

.jelly-panel__bubble--assistant {
  max-width: 92%;
  overflow-x: hidden;
}

.jelly-panel__bubble--user {
  background: var(--color-line-faint);
  white-space: pre-wrap;
  word-break: break-word;
}

.jelly-panel__message--error .jelly-panel__bubble--assistant {
  border-color: var(--color-danger);
  background: var(--color-bg-subtle);
  color: var(--color-danger-ink);
}

.jelly-panel__thinking {
  color: var(--color-ink-muted);
}

.jelly-panel__caret {
  display: inline-block;
  width: 8px;
  height: 14px;
  margin-left: 2px;
  vertical-align: text-bottom;
  background: var(--color-ink);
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
  color: var(--color-ink-muted);
  font-size: 11px;
  letter-spacing: 0.08em;
}

.jelly-panel__expired {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px dashed var(--color-line);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.jelly-panel__expired-hint {
  color: var(--color-ink-muted);
  font-size: 11px;
  line-height: 1.4;
}

.jelly-panel__retry {
  flex-shrink: 0;
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-sm);
  padding: 4px 10px;
  background: var(--color-surface);
  color: var(--color-ink);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
}

.jelly-panel__retry:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.jelly-panel__action-cards {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.jelly-action-card {
  border: 1px solid var(--color-line-strong);
  border-radius: var(--radius-md);
  padding: 10px 12px;
  background: var(--color-surface);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.jelly-action-card--failed {
  border-color: var(--color-danger-line);
  background: var(--color-danger-soft);
}

.jelly-action-card--dismissed {
  border-color: var(--color-line);
  opacity: 0.72;
}

.jelly-action-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.jelly-action-card__title {
  color: var(--color-ink);
  font-size: 12px;
  font-weight: 600;
  line-height: 1.45;
  word-break: break-word;
}

.jelly-action-card__status {
  flex-shrink: 0;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  padding: 1px 7px;
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.4;
}

.jelly-action-card--failed .jelly-action-card__status {
  border-color: var(--color-danger-line);
  color: var(--color-danger-ink);
}

.jelly-action-card__detail {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 11px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
}

.jelly-action-card__result {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 11px;
  line-height: 1.4;
}

.jelly-action-card__error {
  margin: 0;
  color: var(--color-danger-ink);
  font-size: 11px;
  line-height: 1.45;
}

.jelly-action-card__footer {
  margin-top: 2px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.jelly-action-card__confirm {
  border: 1px solid var(--color-ink);
  border-radius: var(--radius-sm);
  padding: 5px 11px;
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-size: 11px;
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
  font-size: 11px;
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

.jelly-panel__remote-lock {
  margin: 0 0 8px;
  color: var(--color-ink-muted);
  font-size: 11px;
}

.jelly-panel__empty {
  margin: auto 0;
  padding: 16px 4px;
}

.jelly-panel__empty-hint {
  margin: 0 0 10px;
  color: var(--color-ink-muted);
  font-size: 12px;
}

.jelly-panel__chips {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.jelly-panel__chip {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  padding: 9px 11px;
  background: var(--color-surface-raised);
  color: var(--color-ink);
  font-size: 12px;
  text-align: left;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__composer {
  border-top: 1px solid var(--color-line);
  padding: 12px 16px 14px;
  background: var(--color-surface);
}

.jelly-panel__input {
  display: block;
  width: 100%;
  box-sizing: border-box;
  resize: vertical;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  padding: 10px 12px;
  background: var(--color-surface-raised);
  color: var(--color-ink);
  font: inherit;
  font-size: 13px;
  line-height: 1.6;
}

.jelly-panel__input:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 1px;
}

.jelly-panel__actions {
  margin-top: 10px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.jelly-panel__actions-left,
.jelly-panel__actions-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.jelly-panel__dom-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  padding: 5px 10px;
  background: var(--color-surface-raised);
  color: var(--color-ink-muted);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__dom-toggle--active {
  border-color: var(--color-ink);
  background: var(--color-ink);
  color: var(--color-on-strong);
}

.jelly-panel__dom-toggle:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.jelly-panel__dom-dot {
  width: 6px;
  height: 6px;
  border-radius: var(--radius-pill);
  background: var(--color-line-strong);
}

.jelly-panel__dom-toggle--active .jelly-panel__dom-dot {
  background: var(--color-on-strong);
}

.jelly-panel__dom-badge {
  border: 1px solid currentColor;
  border-radius: var(--radius-pill);
  padding: 0 5px;
  font-size: 10px;
  line-height: 1.4;
  opacity: 0.9;
}

.jelly-panel__stop {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  padding: 8px 12px;
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 12px;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    border-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__send {
  border: 1px solid var(--color-ink);
  border-radius: var(--radius-md);
  padding: 8px 16px;
  background: var(--color-ink);
  color: var(--color-on-strong);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition:
    transform var(--motion-fast) var(--motion-ease),
    opacity var(--motion-fast) var(--motion-ease);
}

.jelly-panel__send:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

.jelly-panel__companion-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.jelly-panel__companion-pill {
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  padding: 4px 10px;
  background: var(--color-surface-raised);
  color: var(--color-ink-muted);
  font-size: 11px;
  line-height: 1.4;
  cursor: pointer;
  transition:
    border-color var(--motion-fast) var(--motion-ease),
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease);
}

.jelly-panel__companion-pill:disabled,
.jelly-panel__chip--companion:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

.jelly-panel__quote-pill {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  border: 1px solid var(--color-line-strong);
  border-left: 3px solid var(--color-ink);
  border-radius: var(--radius-sm);
  padding: 8px 10px;
  background: var(--color-surface-raised);
}

.jelly-panel__quote-body {
  min-width: 0;
  flex: 1;
}

.jelly-panel__quote-label {
  display: block;
  margin-bottom: 2px;
  color: var(--color-ink-muted);
  font-size: 11px;
  font-weight: 600;
}

.jelly-panel__quote-text {
  margin: 0;
  color: var(--color-ink);
  font-size: 12px;
  line-height: 1.45;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

.jelly-panel__quote-clear {
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 16px;
  line-height: 1;
  cursor: pointer;
}

.jelly-panel__clear:not(:disabled):active,
.jelly-panel__close:active,
.jelly-panel__chip:active,
.jelly-panel__stop:active,
.jelly-panel__send:not(:disabled):active {
  transform: scale(0.97);
}

@media (hover: hover) and (pointer: fine) {
  .jelly-panel__clear:not(:disabled):hover {
    border-color: var(--color-line-strong);
    color: var(--color-ink);
  }

  .jelly-panel__close:hover {
    background-color: var(--color-hover-surface);
    color: var(--color-ink);
  }

  .jelly-panel__chip:hover {
    border-color: var(--color-line-strong);
    background-color: var(--color-hover-surface);
    color: var(--color-ink);
  }

  .jelly-panel__stop:hover {
    border-color: var(--color-line-strong);
    color: var(--color-ink);
  }

  .jelly-panel__send:not(:disabled):hover {
    opacity: 0.9;
  }
}

/* 面板里的 Markdown 回答不要自带白底（暗色下会变成白块）。 */
:deep(.jelly-panel__markdown) {
  background: transparent;
  color: inherit;
  padding: 0;
  font-size: 13px;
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

  .jelly-panel__clear:not(:disabled):active,
  .jelly-panel__close:active,
  .jelly-panel__chip:active,
  .jelly-panel__stop:active,
  .jelly-panel__send:not(:disabled):active {
    transform: none;
  }
}
</style>
