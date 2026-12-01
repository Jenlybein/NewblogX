<script setup lang="ts">
/**
 * 申诉处置（ADR-0035）：4 列高可读队列 + 弹窗填写驳回理由。
 *
 * 通过会撤销对应违规事件并重算有效分，分数低于处罚线时自动解除禁言；
 * 驳回必须填写理由，该文案会原样通过站内信发给用户。
 */
import { computed, h, onMounted, ref, watch } from 'vue'
import {
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NInput,
  NModal,
  NPagination,
  NSpace,
  NTab,
  NTabs,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { getModerationAppeals, handleModerationAppeal } from '~/services/admin'
import type { ModerationAppealItem } from '~/types/api'
import { formatDateTime, shortId } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const statusTab = ref<'pending' | 'approved' | 'rejected' | 'all'>('pending')
const appeals = ref<ModerationAppealItem[]>([])
const page = ref(1)
const pageSize = ref(10)

const rejectTarget = ref<ModerationAppealItem | null>(null)
const rejectNote = ref('')
const rejecting = ref(false)

const rejectVisible = computed({
  get: () => rejectTarget.value !== null,
  set: (value: boolean) => {
    if (!value) {
      rejectTarget.value = null
      rejectNote.value = ''
    }
  },
})

const pagedAppeals = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return appeals.value.slice(start, start + pageSize.value)
})

function statusTagType(status: string) {
  if (status === 'approved') return 'success' as const
  if (status === 'rejected') return 'error' as const
  return 'warning' as const
}

function statusLabel(status: string) {
  if (status === 'pending') return '待处理'
  if (status === 'approved') return '已通过'
  if (status === 'rejected') return '已驳回'
  return status || '-'
}

const columns = [
  {
    title: '申诉理由',
    key: 'reason',
    minWidth: 320,
    render: (row: ModerationAppealItem) =>
      h('div', { class: 'appeal-reason-cell' }, [
        h('p', { class: 'appeal-reason-text', title: String(row.reason || '') }, String(row.reason || '-')),
        h(
          'span',
          {
            class: 'appeal-reason-meta font-mono',
            title: `申诉 #${row.id || '-'} · 事件 #${row.event_id || '-'}`,
          },
          `#${shortId(String(row.id || ''))} · 事件 #${shortId(String(row.event_id || ''))}`,
        ),
      ]),
  },
  {
    title: '状态',
    key: 'status',
    width: 96,
    render: (row: ModerationAppealItem) =>
      h(
        NTag,
        { size: 'small', bordered: false, type: statusTagType(String(row.status)) },
        { default: () => statusLabel(String(row.status)) },
      ),
  },
  {
    title: '提交时间',
    key: 'created_at',
    width: 150,
    render: (row: ModerationAppealItem) =>
      h('span', { class: 'text-xs tabular-nums' }, formatDateTime(String(row.created_at || ''))),
  },
  {
    title: '处置',
    key: 'actions',
    width: 150,
    render: (row: ModerationAppealItem) => {
      if (row.status !== 'pending') {
        return h('span', { class: 'appeal-note-text', title: String(row.note || '') }, String(row.note || '已处理'))
      }
      return h(NSpace, { size: 6, wrap: false }, {
        default: () => [
          h(
            NButton,
            { size: 'tiny', type: 'primary', secondary: true, onClick: () => confirmApprove(row) },
            { default: () => '通过' },
          ),
          h(
            NButton,
            { size: 'tiny', type: 'warning', secondary: true, onClick: () => openRejectModal(row) },
            { default: () => '驳回' },
          ),
        ],
      })
    },
  },
]

let refreshSeq = 0

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const statusParam = statusTab.value === 'all' ? undefined : statusTab.value
    const data = await getModerationAppeals(statusParam)
    if (seq !== refreshSeq) return
    appeals.value = data.list || []
    const maxPage = Math.max(1, Math.ceil(appeals.value.length / pageSize.value))
    if (page.value > maxPage) {
      page.value = maxPage
    }
  } catch {
    if (seq === refreshSeq) message.error('申诉列表加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function confirmApprove(row: ModerationAppealItem) {
  const id = String(row.id)
  dialog.warning({
    title: '通过申诉',
    content: '通过后会撤销该条违规、重算风险分，分数落到处罚线以下时自动解除禁言。确定吗？',
    positiveText: '通过',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await handleModerationAppeal(id, { approve: true, note: '' })
        message.success('已通过申诉')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `处置失败：${error.message}` : '处置失败，请稍后重试')
      }
    },
  })
}

function openRejectModal(row: ModerationAppealItem) {
  rejectTarget.value = row
  rejectNote.value = ''
}

async function submitReject() {
  if (!rejectTarget.value || rejecting.value) return
  const note = rejectNote.value.trim()
  if (!note) {
    message.warning('驳回必须填写理由')
    return
  }
  rejecting.value = true
  try {
    await handleModerationAppeal(String(rejectTarget.value.id), { approve: false, note })
    message.success('已驳回申诉')
    rejectVisible.value = false
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `处置失败：${error.message}` : '处置失败，请稍后重试')
  } finally {
    rejecting.value = false
  }
}

watch(statusTab, () => {
  page.value = 1
  void refresh()
})
onMounted(() => {
  void refresh()
})
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="appeals-head">
        <div class="appeals-head__title-line">
          <span class="appeals-head__title">申诉处置</span>
          <AdminInfoTip
            label="申诉计分规则"
            text="通过申诉会撤销对应违规事件并重算有效分，分数低于处罚线时自动解除禁言；驳回时填写的理由会原样通过站内信发给用户。"
          />
          <NTag size="small" :bordered="false" class="tabular-nums">共 {{ appeals.length }} 条</NTag>
        </div>
        <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
      </div>
    </template>

    <div class="appeals-toolbar">
      <div class="appeals-tabs-wrap">
        <NTabs v-model:value="statusTab" type="segment" size="small">
          <NTab name="pending">待处理</NTab>
          <NTab name="approved">已通过</NTab>
          <NTab name="rejected">已驳回</NTab>
          <NTab name="all">全部</NTab>
        </NTabs>
      </div>
    </div>

    <NEmpty
      v-if="!loading && appeals.length === 0"
      class="py-10"
      description="暂无符合条件的申诉记录"
    />
    <template v-else>
      <NDataTable
        :columns="columns"
        :data="pagedAppeals"
        :loading="loading"
        :row-key="(row: ModerationAppealItem) => String(row.id || '')"
        :scroll-x="720"
        :bordered="false"
      />
      <div v-if="appeals.length > 0" class="appeals-pager">
        <NPagination
          v-model:page="page"
          v-model:page-size="pageSize"
          :item-count="appeals.length"
          :page-sizes="[10, 20, 50]"
          show-size-picker
        />
      </div>
    </template>
  </NCard>

  <NModal
    v-model:show="rejectVisible"
    preset="card"
    title="驳回申诉"
    style="width: min(500px, 94vw)"
  >
    <div v-if="rejectTarget" class="appeals-modal__body">
      <p class="appeals-modal__quote">{{ rejectTarget.reason }}</p>
      <NInput
        v-model:value="rejectNote"
        type="textarea"
        :autosize="{ minRows: 3, maxRows: 6 }"
        maxlength="512"
        show-count
        placeholder="请输入驳回理由（必填，将原样通过站内信发给用户）"
      />
    </div>
    <template #footer>
      <div class="appeals-modal__footer">
        <NButton size="small" :disabled="rejecting" @click="rejectVisible = false">取消</NButton>
        <NButton size="small" type="error" :loading="rejecting" :disabled="rejecting" @click="submitReject">
          确认驳回
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.appeals-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.appeals-head__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.appeals-head__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.appeals-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.875rem;
}

.appeals-tabs-wrap {
  width: 320px;
  max-width: 100%;
}

.appeal-reason-cell {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  min-width: 0;
}

.appeal-reason-text {
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  margin: 0;
  color: var(--color-ink);
  font-size: 0.875rem;
  line-height: 1.5;
  word-break: break-word;
}

.appeal-reason-meta {
  color: var(--color-ink-faint);
  font-size: 0.6875rem;
}

.appeal-note-text {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.appeals-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1rem;
}

.appeals-modal__body {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.appeals-modal__quote {
  margin: 0;
  padding: 0.625rem 0.75rem;
  border-left: 2px solid var(--color-line-strong);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  line-height: 1.5;
}

.appeals-modal__footer {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
}
</style>
