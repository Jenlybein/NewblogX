<script setup lang="ts">
/**
 * 文章审核队列（`/review/article`）：单卡 6 列零溢出 + 右侧 640px 审核抽屉。
 *
 * 2026-11-27 从 `/content/review` 搬到这里；判据开关（评分 / AI 合规 / 失败兜底）
 * 以紧凑胶囊 + 圆圈 `i` 提示展示，避免多条警告横幅占据首屏。
 */
import { computed, h, onMounted, ref, watch } from 'vue'
import {
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NInput,
  NModal,
  NSelect,
  NSpace,
  NTab,
  NTabs,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import ReviewBodyPreview from '~/components/review/ReviewBodyPreview.vue'
import ForceDemoteModal from '~/components/articles/ForceDemoteModal.vue'
import {
  getArticleReviewReasons,
  getArticleReviewTasks,
  batchReviewArticleTasks,
  reviewArticleTask,
} from '~/services/admin'
import { createHttpRuntimeConfigTransport } from '~/services/runtimeConfigTransport'
import type { ArticleReviewReasonItem, ArticleReviewTaskItem } from '~/types/api'
import { formatDateTime } from '~/utils/format'
import { complianceVerdictMeta, riskLabelText, riskLevelMeta } from '~/utils/reviewRisk'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const page = ref(1)
const limit = ref(10)
const total = ref(0)
const statusTab = ref<'pending' | 'approved' | 'rejected' | 'canceled' | 'all'>('pending')
const status = computed<'pending' | 'approved' | 'rejected' | 'canceled' | undefined>(() =>
  statusTab.value === 'all' ? undefined : statusTab.value,
)

const scoreEnabled = ref(true)
const aiComplianceEnabled = ref(true)
const aiReleaseFallback = ref(false)

async function loadJudgeSwitches() {
  try {
    const site = await createHttpRuntimeConfigTransport().readSection('site')
    scoreEnabled.value = site.article?.score_enabled !== false
    aiComplianceEnabled.value = site.article?.ai_compliance_enabled !== false
    aiReleaseFallback.value = site.article?.ai_failure_action === "release"
  } catch {
    // 配置读不到只是少了状态提示，不阻断审核队列本身。
  }
}

const sort = ref<'created_at' | 'risk'>('created_at')
const rows = ref<ArticleReviewTaskItem[]>([])
const activeTask = ref<ArticleReviewTaskItem | null>(null)
const drawerOpen = ref(false)

function openReviewDrawer(row: ArticleReviewTaskItem) {
  activeTask.value = row
  drawerOpen.value = true
}

const rejectTarget = ref<ArticleReviewTaskItem | null>(null)
const rejectReason = ref('')
const rejectReasonCode = ref<ArticleReviewReasonItem['value'] | null>(null)
const reasonOptions = ref<ArticleReviewReasonItem[]>([])

const checkedKeys = ref<string[]>([])
const pendingReviewIDs = ref<string[]>([])
const rejectVisible = computed({
  get: () => pendingReviewIDs.value.length > 0,
  set: (value: boolean) => {
    if (!value) {
      pendingReviewIDs.value = []
      rejectTarget.value = null
    }
  },
})

const sortOptions = computed(() => [
  { label: '提交时间（默认）', value: 'created_at' },
  {
    label: scoreEnabled.value ? '风险优先' : '风险优先（评分已关闭，不可用）',
    value: 'risk',
    disabled: !scoreEnabled.value,
  },
])

function sourceLabel(value: string) {
  return (
    (
      {
        create: '新建',
        edit: '编辑',
        resubmit: '重提',
        compliance: '合规自动拒',
        risk_check: '内容检查拒',
        model_suspect: '模型存疑',
        model_failure: '模型判定失败',
        force_demote: '管理员退回',
      } as Record<string, string>
    )[value] || value
  )
}

function reviewStatusLabel(value: string) {
  return (
    (
      {
        pending: '待处理',
        approved: '已通过',
        rejected: '已驳回',
        canceled: '已取消',
      } as Record<string, string>
    )[value] || value
  )
}

function reviewStatusType(value: string) {
  if (value === 'approved') return 'success' as const
  if (value === 'rejected') return 'error' as const
  if (value === 'canceled') return 'default' as const
  return 'warning' as const
}

const columns = [
  {
    type: 'selection' as const,
    width: 40,
    disabled: (row: ArticleReviewTaskItem) => row.status !== 'pending',
  },
  {
    title: '文章',
    key: 'article_title',
    minWidth: 230,
    render: (row: ArticleReviewTaskItem) => {
      const scoreTag =
        row.quality_score !== undefined && row.quality_score !== null
          ? `${row.quality_score} 分`
          : null
      const subParts = [row.author_name || '-', sourceLabel(row.source), scoreTag].filter(Boolean)
      return h('div', { class: 'review-title-cell' }, [
        h(
          'button',
          {
            type: 'button',
            class: 'review-title-btn',
            title: row.article_title,
            onClick: () => openReviewDrawer(row),
          },
          row.article_title || '（无标题）',
        ),
        h('div', { class: 'review-title-sub' }, subParts.join(' · ')),
      ])
    },
  },
  {
    title: '风险',
    key: 'risk_level',
    width: 135,
    render: (row: ArticleReviewTaskItem) => {
      if (!scoreEnabled.value) {
        return h(
          NTag,
          { size: 'small', type: 'default', bordered: false },
          { default: () => '未评估' },
        )
      }
      const meta = riskLevelMeta(row.risk_level)
      const labels = (row.risk_labels ?? []).map((code) =>
        h(
          NTag,
          { size: 'tiny', bordered: false, type: 'info' },
          { default: () => riskLabelText(code) },
        ),
      )
      return h(
        NSpace,
        { size: 4, wrap: true },
        {
          default: () => [
            h(NTag, { size: 'small', type: meta.type }, { default: () => meta.label }),
            ...labels,
          ],
        },
      )
    },
  },
  {
    title: '合规',
    key: 'compliance',
    width: 120,
    render: (row: ArticleReviewTaskItem) => {
      const compliance = row.compliance
      if (!compliance) {
        return h(
          NTag,
          { size: 'small', type: 'default', bordered: false },
          {
            default: () =>
              aiComplianceEnabled.value
                ? '未判定'
                : '未判定（未开启 AI 合规判定）',
          },
        )
      }
      const meta = complianceVerdictMeta(compliance.verdict)
      return h(NTag, { size: 'small', type: meta.type }, { default: () => meta.label })
    },
  },
  {
    title: '状态与时间',
    key: 'created_at',
    width: 150,
    render: (row: ArticleReviewTaskItem) =>
      h('div', { class: 'review-time-cell' }, [
        h(
          NTag,
          { type: reviewStatusType(row.status), size: 'tiny', bordered: false },
          { default: () => reviewStatusLabel(row.status) },
        ),
        h('span', { class: 'review-time-text tabular-nums' }, formatDateTime(row.created_at)),
      ]),
  },
  {
    title: '处理',
    key: 'actions',
    width: 175,
    render: (row: ArticleReviewTaskItem) => {
      const isPending = row.status === 'pending'
      return h(
        NSpace,
        { size: 6, wrap: false },
        {
          default: () => [
            h(
              NButton,
              {
                size: 'tiny',
                quaternary: true,
                onClick: () => openReviewDrawer(row),
              },
              { default: () => (isPending ? '审阅' : '查看') },
            ),
            ...(isPending
              ? [
                  h(
                    NButton,
                    {
                      size: 'tiny',
                      type: 'primary',
                      onClick: () => approve(row),
                    },
                    { default: () => '通过' },
                  ),
                  h(
                    NButton,
                    {
                      size: 'tiny',
                      tertiary: true,
                      type: 'error',
                      onClick: () => openReject(row),
                    },
                    { default: () => '驳回' },
                  ),
                ]
              : row.status === 'approved' && row.article_id
                ? [
                    h(
                      NButton,
                      {
                        size: 'tiny',
                        tertiary: true,
                        onClick: () => openForceDemote(row),
                      },
                      { default: () => '退回草稿' },
                    ),
                  ]
                : []),
          ],
        },
      )
    },
  },
]

let refreshSeq = 0
const rejecting = ref(false)

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await getArticleReviewTasks({
      page: page.value,
      limit: limit.value,
      status: status.value,
      sort: sort.value,
    })
    if (seq !== refreshSeq) return
    rows.value = data.list
    total.value = data.count
    if (activeTask.value) {
      const fresh = rows.value.find(item => item.id === activeTask.value?.id)
      if (fresh) {
        activeTask.value = fresh
      }
    }
  } catch {
    if (seq === refreshSeq) message.error('审核队列加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function qualityLine(row: ArticleReviewTaskItem): string {
  const pass = row.quality_pass_score ?? 0
  const score = row.quality_score
  if (score === undefined || score === null) {
    return `当前分数未知（放行线 ${pass} 分）`
  }
  const verdict = score >= pass ? '已过线' : '低于放行线'
  return `当前 ${score} 分（放行线 ${pass} 分，${verdict}）`
}

function approve(row: ArticleReviewTaskItem) {
  dialog.warning({
    title: '确认通过审核',
    content: `文章「${row.article_title}」将进入发布态。${qualityLine(row)}。`,
    positiveText: '通过',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await reviewArticleTask(row.id, { status: 3 })
        message.success('已通过审核')
        if (activeTask.value?.id === row.id) {
          drawerOpen.value = false
        }
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `通过失败：${error.message}` : '通过失败，请稍后重试')
      }
    },
  })
}

function openReject(row: ArticleReviewTaskItem) {
  rejectTarget.value = row
  pendingReviewIDs.value = [row.id]
  rejectReasonCode.value = null
  rejectReason.value = ''
}

const demoteTarget = ref<{ id: string; title: string } | null>(null)
const demoteVisible = ref(false)

function openForceDemote(row: ArticleReviewTaskItem) {
  if (!row.article_id) return
  demoteTarget.value = {
    id: row.article_id,
    title: row.article_title || '该文章',
  }
  demoteVisible.value = true
}

function openBatchReject() {
  if (checkedKeys.value.length === 0) return
  rejectTarget.value = null
  pendingReviewIDs.value = [...checkedKeys.value]
  rejectReasonCode.value = null
  rejectReason.value = ''
  rejectVisible.value = true
}

function batchApprove() {
  if (checkedKeys.value.length === 0) return
  const picked = rows.value.filter(row => checkedKeys.value.includes(row.id))
  const pass = picked.find(row => row.quality_pass_score !== undefined)?.quality_pass_score ?? 0
  const below = picked.filter(
    row =>
      row.quality_score !== undefined && row.quality_score !== null && row.quality_score < pass,
  ).length
  const unknown = picked.filter(
    row => row.quality_score === undefined || row.quality_score === null,
  ).length

  const parts = [`将把勾选的 ${picked.length} 篇文章推向发布态。`]
  parts.push(`其中 ${below} 篇低于放行线 ${pass} 分，${unknown} 篇分数未知。`)
  dialog.warning({
    title: '确认批量通过',
    content: parts.join(''),
    positiveText: '通过',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        const result = await batchReviewArticleTasks(checkedKeys.value, {
          status: 3,
        })
        reportBatch(result.succeeded, result.failed?.length ?? 0)
        checkedKeys.value = []
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `批量通过失败：${error.message}` : '批量通过失败，请稍后重试')
      }
    },
  })
}

async function reject() {
  if (rejecting.value) return
  if (!rejectReasonCode.value) {
    message.warning('请选择驳回原因')
    return
  }
  const ids = pendingReviewIDs.value
  if (ids.length === 0) return

  rejecting.value = true
  try {
    if (ids.length === 1) {
      await reviewArticleTask(ids[0]!, {
        status: 4,
        reason_code: rejectReasonCode.value,
        reason: rejectReason.value.trim(),
      })
      message.success('已驳回审核任务')
      if (activeTask.value?.id === ids[0]) {
        drawerOpen.value = false
      }
    } else {
      const result = await batchReviewArticleTasks(ids, {
        status: 4,
        reason_code: rejectReasonCode.value,
        reason: rejectReason.value.trim(),
      })
      reportBatch(result.succeeded, result.failed?.length ?? 0)
    }
    rejectTarget.value = null
    pendingReviewIDs.value = []
    checkedKeys.value = []
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `驳回失败：${error.message}` : '驳回失败，请稍后重试')
  } finally {
    rejecting.value = false
  }
}

function reportBatch(succeeded: number, failed: number) {
  if (failed === 0) {
    message.success(`已处理 ${succeeded} 条`)
    return
  }
  message.warning(`成功 ${succeeded} 条，失败 ${failed} 条（可能已被其他管理员处理）`)
}

watch([statusTab, sort], () => {
  checkedKeys.value = []
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
})
watch(page, () => {
  checkedKeys.value = []
  void refresh()
})
onMounted(async () => {
  await loadJudgeSwitches()
  await refresh()
  try {
    reasonOptions.value = await getArticleReviewReasons()
  } catch {
    message.error('驳回原因列表加载失败，可刷新页面重试')
  }
})
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="review-head">
        <div class="review-head__left">
          <span class="review-head__title">文章审核</span>
          <AdminInfoTip
            label="文章审核说明"
            text="点击文章标题或「审阅」可在右侧抽屉阅读完整正文、核对评分与 AI 合规结论并直接处置。"
          />
          <NTag size="small" :bordered="false" class="tabular-nums">共 {{ total }} 条</NTag>

          <!-- 判据开关紧凑胶囊 + 圆圈 i（互斥 else-if 保持语义准确） -->
          <span v-if="!scoreEnabled" class="review-pill-group">
            <NTag size="small" type="warning" round>评分已关闭</NTag>
            <AdminInfoTip
              label="质量评分已关闭说明"
              text="站点已关闭「文章质量评分」，风险列显示「未评估」且风险排序不可用：风险标签全部由分数派生。"
            />
          </span>
          <span v-if="!aiComplianceEnabled" class="review-pill-group">
            <NTag size="small" type="warning" round>AI 合规已关闭</NTag>
            <AdminInfoTip
              label="AI 合规判定已关闭说明"
              text="站点已关闭「AI 合规判定」，合规列显示「未判定（未开启 AI 合规判定）」：这些文章没有模型结论，质量过线即已对读者可见。"
            />
          </span>
          <span v-else-if="aiReleaseFallback" class="review-pill-group">
            <NTag size="small" type="warning" round>AI 失败将直接放行</NTag>
            <AdminInfoTip
              label="AI 失败兜底说明"
              text="AI 不可用落点设为「直接放行」：显示「未判定」的文章可能是调不到模型就放行的兜底结果，而不是还没判。"
            />
          </span>
        </div>

        <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
      </div>
    </template>

    <!-- 状态分段切换 + 排序 -->
    <div class="review-toolbar">
      <div class="review-tabs-wrap">
        <NTabs v-model:value="statusTab" type="segment" size="small">
          <NTab name="pending">待处理</NTab>
          <NTab name="approved">已通过</NTab>
          <NTab name="rejected">已驳回</NTab>
          <NTab name="canceled">已取消</NTab>
          <NTab name="all">全部</NTab>
        </NTabs>
      </div>

      <NSelect v-model:value="sort" :options="sortOptions" size="small" class="review-sort-select" />
    </div>

    <!-- 上下文批量操作条：仅勾选时出现 -->
    <div v-if="checkedKeys.length > 0" class="review-batch-bar">
      <span class="review-batch-bar__count tabular-nums">已选 {{ checkedKeys.length }} 篇</span>
      <NSpace :size="8">
        <NButton size="small" type="primary" @click="batchApprove">
          批量通过（{{ checkedKeys.length }}）
        </NButton>
        <NButton size="small" type="error" secondary @click="openBatchReject">
          批量驳回（{{ checkedKeys.length }}）
        </NButton>
        <NButton size="small" quaternary @click="checkedKeys = []">取消选择</NButton>
      </NSpace>
    </div>

    <NEmpty
      v-if="!loading && rows.length === 0"
      class="py-10"
      description="队列为空：没有符合条件的审核任务"
    />
    <NDataTable
      v-else
      v-model:checked-row-keys="checkedKeys"
      :row-key="(row: ArticleReviewTaskItem) => row.id"
      :columns="columns"
      :data="rows"
      :loading="loading"
      :scroll-x="855"
      :pagination="{
        page,
        pageSize: limit,
        itemCount: total,
        onUpdatePage: (next: number) => (page = next),
      }"
      :bordered="false"
    />
  </NCard>

  <!-- 右侧 640px 审核抽屉（含正文、评分/风险明细与底部直达操作） -->
  <ReviewBodyPreview
    v-model:show="drawerOpen"
    :show-trigger="false"
    :task="activeTask"
    :score-enabled="scoreEnabled"
    :ai-compliance-enabled="aiComplianceEnabled"
    @approve="approve"
    @reject="openReject"
    @demote="openForceDemote"
  />

  <NModal
    v-model:show="rejectVisible"
    preset="card"
    class="max-w-[560px]"
    :title="
      pendingReviewIDs.length > 1 ? `批量驳回 ${pendingReviewIDs.length} 条任务` : '驳回文章'
    "
  >
    <NSpace vertical>
      <p v-if="rejectTarget" class="muted m-0">
        {{ rejectTarget.article_title }}
      </p>
      <p v-else class="muted m-0">
        同一条原因会应用到勾选的全部 {{ pendingReviewIDs.length }} 条任务。
      </p>
      <NSelect
        v-model:value="rejectReasonCode"
        :options="reasonOptions"
        placeholder="请选择驳回原因（必选）"
      />
      <NInput
        v-model:value="rejectReason"
        type="textarea"
        :autosize="{ minRows: 3, maxRows: 6 }"
        placeholder="补充说明（可选；选『其他原因』时必填）"
      />
      <div class="flex justify-end gap-3">
        <NButton :disabled="rejecting" @click="rejectVisible = false">取消</NButton>
        <NButton type="error" :loading="rejecting" :disabled="rejecting" @click="reject">确认驳回</NButton>
      </div>
    </NSpace>
  </NModal>

  <ForceDemoteModal
    v-if="demoteTarget"
    v-model:show="demoteVisible"
    :article-id="demoteTarget.id"
    :article-title="demoteTarget.title"
    @done="() => { drawerOpen = false; refresh() }"
  />
</template>

<style scoped>
.review-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.review-head__left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.review-head__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.review-pill-group {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.review-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1rem;
  margin-bottom: 0.875rem;
}

.review-tabs-wrap {
  width: 390px;
  max-width: 100%;
}

.review-sort-select {
  width: 210px;
  max-width: 100%;
}

.review-batch-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.875rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.review-batch-bar__count {
  color: var(--color-ink);
  font-size: 0.8125rem;
  font-weight: 500;
}

.review-title-cell {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  min-width: 0;
}

.review-title-btn {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (hover: hover) and (pointer: fine) {
  .review-title-btn:hover {
    color: var(--color-link);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.review-title-sub {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.review-time-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.25rem;
}

.review-time-text {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}
</style>
