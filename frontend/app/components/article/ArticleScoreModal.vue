<script setup lang="ts">
import type { AiArticleScoringIssue, AiArticleScoringResponseData } from "~/types/api";
import { computed } from "vue";
import { NButton, NCard, NEmpty, NModal, NProgress, NTag } from "naive-ui";
import { formatDateTimeLabel } from "~/utils/format";
import { scoreDimensionLabel } from "~/utils/scoreDimensions";
import { useMotionPreference } from "~/composables/useMotionPreference";
import { usePointerSpecular } from "~/composables/usePointerSpecular";

const props = defineProps<{
  show: boolean;
  loading: boolean;
  refreshing?: boolean;
  data: AiArticleScoringResponseData | null;
  title?: string;
  allowRefresh?: boolean;
  refreshLabel?: string;
  emptyText?: string;
}>();

const emit = defineEmits<{
  "update:show": [value: boolean];
  refresh: [];
}>();

// 弹窗是厚玻璃浮层：指针镜面高光由统一 composable 写入 --mx/--my（移动端 / 减少动态关闭）。
const { handlePointerMove } = usePointerSpecular();
const { prefersReducedMotion } = useMotionPreference();

// 契约里 dimension.name 是 string（后端是 string，没有枚举约束），
// 所以 map 用 string 做 key，查不到时用下面的兜底值。
const dimensionFallback = {
  color: "var(--color-ink-muted)",
  railColor: "var(--color-line-faint)",
};
// 维度配色只消费语义 token（禁止第六个色相）；NProgress 接受 CSS 变量，明暗两态自动跟随。
// 中文名来自 utils/scoreDimensions 的唯一一处映射（ADR-0023），这里只管颜色。
const dimensionMetaMap: Record<string, { color: string; railColor: string }> = {
  clarity: { color: "var(--color-ink)", railColor: "var(--color-line-faint)" },
  structure: { color: "var(--color-ink-muted)", railColor: "var(--color-line-faint)" },
  completeness: { color: "var(--color-ink)", railColor: "var(--color-line-faint)" },
  readability: { color: "var(--color-ink-muted)", railColor: "var(--color-line-faint)" },
  persuasiveness: { color: "var(--color-danger)", railColor: "var(--color-danger-soft)" },
  language: { color: "var(--color-ink-muted)", railColor: "var(--color-line-faint)" },
};

const modalTitle = computed(() => props.title || "文章质量评分");
const totalScoreLabel = computed(() => {
  if (!props.data?.has_score) {
    return "--";
  }
  return String(props.data.total_score ?? "--");
});
const dimensions = computed(() => props.data?.dimensions || []);
const issues = computed(() => props.data?.main_issues || []);
const hasDetails = computed(() => Boolean(props.data?.overall_comment || issues.value.length || dimensions.value.some((item) => item.reason)));

function close() {
  emit("update:show", false);
}

function getDimensionMeta(name: string) {
  return dimensionMetaMap[name] ?? dimensionFallback;
}

function resolveIssueAnchor(issue: AiArticleScoringIssue) {
  return issue.positions
    .map((item) => {
      if (!item.paragraph && !item.quote) return "";
      if (!item.paragraph) return `“${item.quote}”`;
      return `第 ${item.paragraph} 段 · “${item.quote}”`;
    })
    .filter(Boolean)
    .join(" / ");
}
</script>

<template>
  <NModal :show="show" class="article-score-modal" @update:show="emit('update:show', $event)">
    <NCard
      :title="modalTitle"
      :bordered="false"
      closable
      class="article-score-card glass-thick"
      :style="{ '--n-color': 'var(--glass-thick-fill)', '--n-border-radius': 'var(--radius-xl)' }"
      @close="close"
      @pointermove="handlePointerMove"
    >
      <div v-if="loading" class="article-score-loading">
        <div class="article-score-loading__ring" />
        <span>{{ refreshing ? "正在重新获取最新评分…" : "正在读取评分内容…" }}</span>
      </div>

      <div v-else-if="!data?.has_score" class="article-score-empty">
        <NEmpty :description="emptyText || '当前还没有可用评分记录。'" />
      </div>

      <div v-else class="article-score-body">
        <section class="article-score-hero">
          <div>
            <div class="article-score-hero__eyebrow">综合评分</div>
            <div class="article-score-hero__total tabular-nums">{{ totalScoreLabel }}</div>
            <div class="article-score-hero__meta">
              <NTag v-if="data.score_level" round size="small" :bordered="false" type="info">{{ data.score_level }}</NTag>
              <NTag v-if="data.article_type" round size="small" :bordered="false">{{ data.article_type }}</NTag>
              <span v-if="data.created_at" class="article-score-hero__time tabular-nums">
                {{ formatDateTimeLabel(data.created_at) }}
              </span>
            </div>
          </div>

          <div v-if="typeof data.ai_total_score === 'number'" class="article-score-hero__side">
            <span class="article-score-hero__side-label">AI 原始分</span>
            <strong class="tabular-nums">{{ data.ai_total_score }}</strong>
          </div>
        </section>

        <section class="article-score-grid">
          <article
            v-for="dimension in dimensions"
            :key="dimension.name"
            class="article-score-dimension">
            <div class="article-score-dimension__top">
              <strong>{{ scoreDimensionLabel(dimension.name) }}</strong>
              <span class="tabular-nums">{{ dimension.score }}</span>
            </div>
            <NProgress
              type="line"
              :percentage="dimension.score"
              :height="8"
              :show-indicator="false"
              :processing="!prefersReducedMotion"
              :color="getDimensionMeta(dimension.name).color"
              :rail-color="getDimensionMeta(dimension.name).railColor" />
            <p v-if="dimension.reason" class="article-score-dimension__reason">{{ dimension.reason }}</p>
          </article>
        </section>

        <section v-if="data.overall_comment" class="article-score-section">
          <h3 class="article-score-section__title">综合建议</h3>
          <p class="article-score-section__comment">{{ data.overall_comment }}</p>
        </section>

        <section v-if="issues.length" class="article-score-section">
          <h3 class="article-score-section__title">主要问题</h3>
          <div class="article-score-issues">
            <article v-for="(issue, index) in issues" :key="index" class="article-score-issue">
              <div class="article-score-issue__index tabular-nums">{{ String(index + 1).padStart(2, "0") }}</div>
              <div class="article-score-issue__content">
                <p class="article-score-issue__reason">{{ issue.reason }}</p>
                <p v-if="resolveIssueAnchor(issue)" class="article-score-issue__anchor">{{ resolveIssueAnchor(issue) }}</p>
                <p class="article-score-issue__suggestion">建议：{{ issue.suggestion }}</p>
              </div>
            </article>
          </div>
        </section>

        <section v-if="!hasDetails" class="article-score-section article-score-section--compact">
          <h3 class="article-score-section__title">维度摘要</h3>
          <p class="article-score-section__comment">当前模式只展示公开维度分与等级，详细问题和综合建议仅作者可见。</p>
        </section>
      </div>

      <template #footer>
        <div class="article-score-footer">
          <NButton quaternary @click="close">关闭</NButton>
          <NButton v-if="allowRefresh" type="primary" :loading="refreshing" @click="emit('refresh')">
            {{ refreshLabel || "重新获取" }}
          </NButton>
        </div>
      </template>
    </NCard>
  </NModal>
</template>

<style scoped>
.article-score-modal {
  width: min(980px, calc(100vw - 32px));
}

/* 结构件圆角按阶梯取值：弹窗 28、卡片 20、控件/维度块 14。 */
.article-score-card {
  border-radius: var(--radius-xl);
}

/*
 * 980 玻璃面板里只保留**一个真正的面**：总分块（`.article-score-hero`）。
 *
 * 票 423 第 11 项 / 票 437 评审：此前 hero、AI 原始分、每个维度、每个分区、每条问题
 * 都是 `--color-surface-raised` / `--color-bg-subtle` 的不透明块，玻璃面板里又叠了
 * 五六层"卡中卡中卡"，读起来像一堆互相嵌套的纸板。现在除 hero 外全部改透明，
 * 分区只留**分隔线**（`border-top` 发丝线）与**标题色**（`--color-ink`）；
 * 正文仍用 `--color-ink` / `--color-ink-muted`，对比度与原来同档。
 */

.article-score-loading,
.article-score-empty {
  min-height: 360px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 14px;
}

.article-score-loading {
  color: var(--color-ink-muted);
}

.article-score-loading__ring {
  width: 30px;
  height: 30px;
  border-radius: var(--radius-pill);
  border: 3px solid var(--color-line);
  border-top-color: var(--color-ink);
  animation: article-score-spin 0.9s linear infinite;
}

.article-score-body {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.article-score-hero {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 20px;
  padding: 20px 22px;
  border-radius: var(--radius-lg);
  background: var(--color-bg-subtle);
  border: 1px solid var(--color-line);
}

.article-score-hero__eyebrow {
  font-size: 12px;
  letter-spacing: 0.18em;
  color: var(--color-ink-muted);
}

.article-score-hero__total {
  margin-top: 8px;
  font-size: clamp(40px, 7vw, 62px);
  line-height: 1;
  font-weight: 800;
  color: var(--color-ink);
}

.article-score-hero__meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 12px;
}

.article-score-hero__time {
  color: var(--color-ink-muted);
  font-size: 13px;
}

.article-score-hero__side {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 110px;
  padding: 0 0 0 18px;
  /* 不再自成一块：只留一条左侧分隔线，读作总分块里的第二列。 */
  border-left: 1px solid var(--color-line-faint);
  background: transparent;
  color: var(--color-ink);
}

.article-score-hero__side-label {
  font-size: 12px;
  color: var(--color-ink-muted);
}

.article-score-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}

.article-score-dimension {
  /* 透明分区：只留一条顶部发丝线把维度与上一块分开，不铺面、不描边。 */
  padding: 14px 0 0;
  border: 0;
  border-top: 1px solid var(--color-line-faint);
  border-radius: 0;
  background: transparent;
}

.article-score-dimension__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  color: var(--color-ink);
}

.article-score-dimension__reason {
  margin: 10px 0 0;
  font-size: 13px;
  line-height: 1.75;
  color: var(--color-ink-muted);
}

.article-score-section {
  /* 分区=标题 + 分隔线，不铺面：标题色本身撑起层级（票 423 第 11 项）。 */
  padding: 20px 0 0;
  border: 0;
  border-top: 1px solid var(--color-line-faint);
  border-radius: 0;
  background: transparent;
}

.article-score-section--compact {
  /* 「维度摘要」是同一套透明分区，不需要第二层底色。 */
  background: transparent;
}

.article-score-section__title {
  font-size: 18px;
  font-weight: 700;
  color: var(--color-ink);
}

.article-score-section__comment {
  margin: 12px 0 0;
  line-height: 1.82;
  color: var(--color-ink-muted);
}

.article-score-issues {
  margin-top: 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.article-score-issue {
  display: grid;
  grid-template-columns: 40px minmax(0, 1fr);
  gap: 14px;
  padding: 14px 0 0;
  /* 问题条目不再是一张张抬升卡：透明条目 + 顶部发丝线，序号做唯一的小记号。 */
  border-top: 1px solid var(--color-line-faint);
  border-radius: 0;
  background: transparent;
}

.article-score-issue__index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: var(--radius-md);
  border: 1px solid var(--color-line-faint);
  /* 序号是 40px 的小记号，不是"面"：透明底 + 发丝描边即可。 */
  background: transparent;
  color: var(--color-ink);
  font-weight: 700;
}

.article-score-issue__reason,
.article-score-issue__anchor,
.article-score-issue__suggestion {
  margin: 0;
  line-height: 1.78;
}

.article-score-issue__reason {
  color: var(--color-ink);
  font-weight: 600;
}

.article-score-issue__anchor {
  margin-top: 6px;
  color: var(--color-ink-muted);
  font-size: 13px;
}

.article-score-issue__suggestion {
  margin-top: 6px;
  color: var(--color-ink-muted);
}

.article-score-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

@keyframes article-score-spin {
  to {
    transform: rotate(360deg);
  }
}

/* 无限循环的加载指示器必须尊重「减少动态」：停在初始相位而不是继续转。 */
@media (prefers-reduced-motion: reduce) {
  .article-score-loading__ring {
    animation: none;
  }
}

@media (max-width: 820px) {
  .article-score-grid {
    grid-template-columns: 1fr;
  }

  .article-score-hero {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>

