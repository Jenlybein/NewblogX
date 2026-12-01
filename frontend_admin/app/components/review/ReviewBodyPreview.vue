<script setup lang="ts">
/**
 * 文章审核右侧抽屉（640px，支持按需拉取正文、错误重试、评分/风险明细与底部直达处置）。
 *
 * 两种使用形态：
 *  1. 触发按钮模式（默认 `showTrigger: true`）：自带「查看正文」按钮，点开按需拉取；
 *  2. 受控抽屉模式（`showTrigger: false` + `v-model:show` + `task`）：由列表页点击标题/按钮打开，
 *     完整呈现评分、风险标签、AI 合规理由、Markdown 正文与底部通过/驳回/退回草稿动作。
 *
 * 渲染安全：`markdown-it` 固定 `html: false`，防止作者正文内联 HTML 在后台执行。
 */
import { computed, ref, watch } from 'vue'
import { NButton, NDrawer, NDrawerContent, NSpace, NSpin, NTag } from 'naive-ui'
import MarkdownIt from 'markdown-it'
import { getReviewTaskContent } from '~/services/admin'
import type { ArticleReviewTaskItem } from '~/types/api'
import { formatDateTime } from '~/utils/format'
import { complianceVerdictMeta, riskLabelText, riskLevelMeta } from '~/utils/reviewRisk'

const props = withDefaults(defineProps<{
  taskId?: string
  articleTitle?: string
  /** 受控打开态（不传时由组件内部管理）。 */
  show?: boolean
  /** 是否渲染内置的「查看正文」触发按钮。 */
  showTrigger?: boolean
  /** 完整任务对象（受控审核抽屉模式用于展示评分、风险与底部直达操作）。 */
  task?: ArticleReviewTaskItem | null
  scoreEnabled?: boolean
  aiComplianceEnabled?: boolean
}>(), {
  taskId: undefined,
  articleTitle: undefined,
  show: undefined,
  showTrigger: true,
  task: null,
  scoreEnabled: true,
  aiComplianceEnabled: true,
})

const emit = defineEmits<{
  'update:show': [value: boolean]
  approve: [task: ArticleReviewTaskItem]
  reject: [task: ArticleReviewTaskItem]
  demote: [task: ArticleReviewTaskItem]
}>()

const md = new MarkdownIt({ html: false, linkify: true, breaks: true })

const internalShow = ref(false)
const visible = computed({
  get: () => (props.show !== undefined ? props.show : internalShow.value),
  set: (value: boolean) => {
    internalShow.value = value
    emit('update:show', value)
  },
})

const effectiveTaskId = computed(() => props.task?.id || props.taskId || '')
const drawerTitle = computed(() => props.task?.article_title || props.articleTitle || '文章正文预览')

const loading = ref(false)
const error = ref('')
const content = ref('')
const contentCache = new Map<string, string>()

const rendered = computed(() => (content.value ? md.render(content.value) : ''))
const isEmpty = computed(() => !loading.value && !error.value && !content.value.trim())

const scoreSummary = computed(() => {
  const task = props.task
  if (!task) return null
  const pass = task.quality_pass_score ?? 0
  const score = task.quality_score
  if (score === undefined || score === null) {
    return { text: `分数未知（放行线 ${pass} 分）`, passed: null as boolean | null }
  }
  const passed = score >= pass
  return {
    text: `${score} 分（放行线 ${pass} 分 · ${passed ? '已过线' : '低于放行线'}）`,
    passed,
  }
})

let fetchSeq = 0

async function loadContent(id: string, force = false) {
  if (!id) return
  if (!force && contentCache.has(id)) {
    content.value = contentCache.get(id) ?? ''
    error.value = ''
    return
  }
  const seq = ++fetchSeq
  loading.value = true
  error.value = ''
  content.value = ''
  try {
    const payload = await getReviewTaskContent(id)
    if (seq !== fetchSeq) return
    const next = payload.content ?? ''
    contentCache.set(id, next)
    content.value = next
  } catch (e) {
    if (seq !== fetchSeq) return
    error.value = e instanceof Error ? `正文加载失败：${e.message}` : '正文加载失败，请稍后重试'
  } finally {
    if (seq === fetchSeq) loading.value = false
  }
}

function open() {
  if (!effectiveTaskId.value) return
  if (!visible.value) {
    visible.value = true
    return
  }
  void loadContent(effectiveTaskId.value)
}

async function retry() {
  if (!effectiveTaskId.value) return
  await loadContent(effectiveTaskId.value, true)
}

watch(
  [() => visible.value, () => effectiveTaskId.value],
  ([isOpen, id]) => {
    if (isOpen && id) {
      void loadContent(id)
    }
  },
  { immediate: true },
)
</script>

<template>
  <div class="review-body">
    <NButton
      v-if="showTrigger"
      text
      size="tiny"
      type="primary"
      :disabled="!effectiveTaskId"
      data-role="review-body-open"
      @click="open"
    >
      查看正文
    </NButton>

    <NDrawer
      v-model:show="visible"
      placement="right"
      style="width: min(640px, 100vw)"
    >
      <NDrawerContent :title="drawerTitle" closable>
        <!-- 任务元信息与评分/风险/合规摘要（受控审核抽屉模式） -->
        <section v-if="task" class="review-drawer__summary" data-role="review-drawer-summary">
          <div class="review-drawer__meta-row">
            <span class="review-drawer__meta-item">作者：<strong>{{ task.author_name || '-' }}</strong></span>
            <span class="review-drawer__meta-item tabular-nums">提交：{{ formatDateTime(task.created_at) }}</span>
            <span v-if="scoreSummary" class="review-drawer__meta-item tabular-nums">
              质量分：
              <NTag
                size="tiny"
                :bordered="false"
                :type="scoreSummary.passed === null ? 'default' : scoreSummary.passed ? 'success' : 'warning'"
              >
                {{ scoreSummary.text }}
              </NTag>
            </span>
          </div>

          <div class="review-drawer__signals">
            <div class="review-drawer__signal-row">
              <span class="review-drawer__signal-label">风险判定</span>
              <NSpace :size="4" wrap>
                <NTag v-if="!scoreEnabled" size="small" :bordered="false">未评估</NTag>
                <template v-else>
                  <NTag size="small" :type="riskLevelMeta(task.risk_level).type">
                    {{ riskLevelMeta(task.risk_level).label }}
                  </NTag>
                  <NTag
                    v-for="code in task.risk_labels ?? []"
                    :key="code"
                    size="small"
                    :bordered="false"
                    type="info"
                  >
                    {{ riskLabelText(code) }}
                  </NTag>
                </template>
              </NSpace>
            </div>

            <div class="review-drawer__signal-row">
              <span class="review-drawer__signal-label">AI 合规</span>
              <div class="review-drawer__compliance-col">
                <NTag v-if="!task.compliance" size="small" :bordered="false">
                  {{ aiComplianceEnabled ? '未判定' : '未判定（未开启 AI 合规判定）' }}
                </NTag>
                <template v-else>
                  <NSpace :size="4" wrap align="center">
                    <NTag size="small" :type="complianceVerdictMeta(task.compliance.verdict).type">
                      {{ complianceVerdictMeta(task.compliance.verdict).label }}
                    </NTag>
                    <NTag
                      v-for="cat in task.compliance.categories ?? []"
                      :key="cat"
                      size="tiny"
                      :bordered="false"
                    >
                      {{ cat }}
                    </NTag>
                  </NSpace>
                  <ul v-if="(task.compliance.reasons ?? []).length" class="review-drawer__reasons">
                    <li v-for="(reason, idx) in task.compliance.reasons" :key="idx">{{ reason }}</li>
                  </ul>
                </template>
              </div>
            </div>

            <div v-if="task.approve_note || task.reason" class="review-drawer__signal-row">
              <span class="review-drawer__signal-label">处理记录</span>
              <span class="text-xs muted">{{ task.approve_note || task.reason }}</span>
            </div>
          </div>
        </section>

        <!-- 正文渲染区 -->
        <NSpin :show="loading">
          <div v-if="error" class="review-body__error" data-role="review-body-error">
            <p class="review-body__hint">{{ error }}</p>
            <NButton size="small" secondary data-role="review-body-retry" @click="retry">
              重试
            </NButton>
          </div>
          <p v-else-if="isEmpty" data-role="review-body-empty" class="review-body__hint">
            正文不可用（文章可能已被删除）。任务本身仍然可以处理。
          </p>
          <!-- eslint-disable-next-line vue/no-v-html -- markdown-it 已关闭内联 HTML，见上方注释 -->
          <div v-else class="review-body__markdown markdown-body" data-role="review-body-content" v-html="rendered" />
        </NSpin>

        <template v-if="task" #footer>
          <div class="review-drawer__footer">
            <NButton
              v-if="task.article_id"
              size="small"
              tertiary
              data-role="review-drawer-demote"
              @click="emit('demote', task)"
            >
              退回草稿
            </NButton>
            <NSpace :size="8">
              <NButton size="small" @click="visible = false">关闭</NButton>
              <template v-if="task.status === 'pending'">
                <NButton
                  size="small"
                  type="error"
                  secondary
                  data-role="review-drawer-reject"
                  @click="emit('reject', task)"
                >
                  驳回
                </NButton>
                <NButton
                  size="small"
                  type="primary"
                  data-role="review-drawer-approve"
                  @click="emit('approve', task)"
                >
                  通过
                </NButton>
              </template>
            </NSpace>
          </div>
        </template>
      </NDrawerContent>
    </NDrawer>
  </div>
</template>

<style scoped>
.review-drawer__summary {
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
  margin-bottom: 1rem;
  padding: 0.75rem 0.875rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.review-drawer__meta-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.review-drawer__meta-item strong {
  color: var(--color-ink);
  font-weight: 600;
}

.review-drawer__signals {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding-top: 0.5rem;
  border-top: 1px solid var(--color-line-faint);
}

.review-drawer__signal-row {
  display: flex;
  align-items: flex-start;
  gap: 0.625rem;
}

.review-drawer__signal-label {
  flex: 0 0 60px;
  padding-top: 2px;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.review-drawer__compliance-col {
  display: flex;
  flex-direction: column;
  gap: 0.375rem;
  min-width: 0;
  flex: 1;
}

.review-drawer__reasons {
  margin: 0;
  padding-left: 1rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.5;
}

.review-body__error {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.625rem;
  padding: 0.75rem 0;
}

.review-body__hint {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 0.875rem;
}

.review-body__markdown {
  color: var(--color-ink);
  font-size: 0.9375rem;
  line-height: 1.75;
  word-break: break-word;
}

.review-body__markdown :deep(h1),
.review-body__markdown :deep(h2),
.review-body__markdown :deep(h3) {
  margin: 1.125rem 0 0.5rem;
  color: var(--color-ink);
  line-height: 1.35;
}

.review-body__markdown :deep(p),
.review-body__markdown :deep(li) {
  margin: 0.5rem 0;
  line-height: 1.75;
}

.review-body__markdown :deep(pre) {
  padding: 0.75rem;
  overflow-x: auto;
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.review-body__markdown :deep(code) {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 0.875em;
}

.review-body__markdown :deep(img) {
  max-width: 100%;
  border-radius: var(--radius-sm);
}

.review-drawer__footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}
</style>
