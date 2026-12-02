<script setup lang="ts">
/**
 * 评论管理（`/articles/comments`）：管理端处置读者站评论（2026-11-27）。
 *
 * 全宽视图：五维筛选 + 批量删除 + 2 行截断正文（点击抽屉看全文与闭环处置）+ 禁言/封禁。
 */
import { h, onMounted, ref } from 'vue'
import { IconCopy, IconDots } from '@tabler/icons-vue'
import {
  NButton,
  NCard,
  NDataTable,
  NDatePicker,
  NDrawer,
  NDrawerContent,
  NDropdown,
  NEmpty,
  NFormItem,
  NInput,
  NModal,
  NSelect,
  NSpace,
  NSpin,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import type { DropdownOption } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import {
  banCommentUser,
  getAdminComments,
  muteCommentUser,
  removeAdminComments,
} from '~/services/admin'
import type { AdminCommentItem } from '~/types/api'
import { buildCommentAdminQuery } from '~/utils/commentAdmin'
import type { CommentAdminFilters } from '~/utils/commentAdmin'
import { formatDateTime, shortId } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const removing = ref(false)
const page = ref(1)
const limit = ref(20)
const hasMore = ref(false)
const rows = ref<AdminCommentItem[]>([])
const checkedKeys = ref<string[]>([])

const keyword = ref('')
const userInput = ref('')
const articleInput = ref('')
const status = ref<'all' | 'published' | 'deleted'>('all')
const range = ref<[number, number] | null>(null)

const applied = ref<CommentAdminFilters>({ keyword: '', userInput: '', articleInput: '', status: 'all', range: null })

const detailTarget = ref<AdminCommentItem | null>(null)

const STATUS_OPTIONS = [
  { label: '全部状态', value: 'all' },
  { label: '已发布', value: 'published' },
  { label: '已删除', value: 'deleted' },
]

function buildQuery() {
  return buildCommentAdminQuery(applied.value, page.value, limit.value)
}

async function refresh() {
  loading.value = true
  try {
    const data = await getAdminComments(buildQuery())
    rows.value = data.list ?? []
    hasMore.value = data.has_more ?? false
  } catch (error) {
    message.error(error instanceof Error ? `评论加载失败：${error.message}` : '评论加载失败')
    rows.value = []
    hasMore.value = false
  } finally {
    loading.value = false
  }
}

function search() {
  applied.value = {
    keyword: keyword.value,
    userInput: userInput.value,
    articleInput: articleInput.value,
    status: status.value,
    range: range.value,
  }
  page.value = 1
  checkedKeys.value = []
  void refresh()
}

function reset() {
  keyword.value = ''
  userInput.value = ''
  articleInput.value = ''
  status.value = 'all'
  range.value = null
  search()
}

function changePage(next: number) {
  page.value = next
  checkedKeys.value = []
  void refresh()
}

async function copyUserId(userId: string) {
  try {
    await navigator.clipboard.writeText(userId)
    message.success('用户 ID 已复制')
  } catch {
    message.error('复制失败，请手动复制')
  }
}

function confirmRemove(ids: string[]) {
  if (ids.length === 0) return
  dialog.warning({
    title: '删除评论',
    content: ids.length === 1
      ? '删除这条评论会连同它下面的全部回复一起删除，且不可恢复。'
      : `删除选中的 ${ids.length} 条评论：一级评论会连同它下面的全部回复一起删除，且不可恢复。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      await performRemove(ids)
    },
  })
}

async function performRemove(ids: string[]) {
  removing.value = true
  try {
    const result = await removeAdminComments(ids)
    const failed = result.failed ?? []
    if (failed.length > 0) {
      message.warning(`已删除 ${result.succeeded ?? 0} 条；${failed.length} 条失败：${failed.map(item => item.message).join('；')}`)
    } else {
      message.success(`已删除 ${result.succeeded ?? 0} 条评论`)
    }
    checkedKeys.value = []
    if (detailTarget.value?.id && ids.includes(detailTarget.value.id)) {
      detailTarget.value = null
    }
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `删除失败：${error.message}` : '删除失败')
  } finally {
    removing.value = false
  }
}

// ── 禁言 / 封禁 ────────────────────────────────────────────
const MUTE_DAYS_OPTIONS = [
  { label: '1 天', value: 1 },
  { label: '7 天', value: 7 },
  { label: '30 天', value: 30 },
  { label: '永久', value: 0 },
]

const muteTarget = ref<AdminCommentItem | null>(null)
const muteDays = ref<number>(7)
const muteReason = ref('')
const muting = ref(false)

function openMute(row: AdminCommentItem) {
  muteTarget.value = row
  muteDays.value = 7
  muteReason.value = ''
}

async function submitMute() {
  const target = muteTarget.value
  if (!target?.user_id) return
  const reason = muteReason.value.trim()
  if (!reason) {
    message.warning('请填写禁言理由（这句话会写进处置记录）')
    return
  }
  muting.value = true
  try {
    const result = await muteCommentUser({ user_id: target.user_id, days: muteDays.value as 1 | 7 | 30 | 0, reason })
    const until = result.muted_until ? formatDateTime(result.muted_until) : ''
    message.success(until ? `已禁言 ${target.user_nickname ?? target.user_id}，到 ${until}` : `已禁言 ${target.user_nickname ?? target.user_id}`)
    muteTarget.value = null
  } catch (error) {
    message.error(error instanceof Error ? `禁言失败：${error.message}` : '禁言失败')
  } finally {
    muting.value = false
  }
}

const banTarget = ref<AdminCommentItem | null>(null)
const banReason = ref('')
const banning = ref(false)

function openBan(row: AdminCommentItem) {
  banTarget.value = row
  banReason.value = ''
}

async function submitBan() {
  const target = banTarget.value
  if (!target?.user_id) return
  banning.value = true
  try {
    await banCommentUser({ user_id: target.user_id, reason: banReason.value.trim() || undefined })
    message.success(`已封禁 ${target.user_nickname ?? target.user_id}（该账号被踢下线，不能登录）`)
    banTarget.value = null
  } catch (error) {
    message.error(error instanceof Error ? `封禁失败：${error.message}` : '封禁失败')
  } finally {
    banning.value = false
  }
}

function moreOptionsFor(row: AdminCommentItem): DropdownOption[] {
  return [
    { label: '查看全文', key: 'detail' },
    { type: 'divider', key: 'd1' },
    { label: '禁言用户', key: 'mute', disabled: !row.user_id },
    { label: '封禁账号', key: 'ban', disabled: !row.user_id },
  ]
}

function handleMoreSelect(row: AdminCommentItem, action: string | number) {
  if (action === 'detail') {
    detailTarget.value = row
    return
  }
  if (action === 'mute') {
    openMute(row)
    return
  }
  if (action === 'ban') {
    openBan(row)
  }
}

const columns = [
  { type: 'selection' as const, width: 40 },
  {
    title: '评论',
    key: 'content',
    minWidth: 280,
    render: (row: AdminCommentItem) => {
      const text = row.content ?? ''
      return h('div', { class: 'comment-admin__content' }, [
        row.deleted
          ? h(NTag, { size: 'small', type: 'default', bordered: false, class: 'self-start' }, { default: () => '已删除' })
          : null,
        h(
          'button',
          {
            type: 'button',
            class: 'comment-admin__text-btn',
            title: '点击查看完整评论',
            'data-role': `comment-view-${row.id}`,
            onClick: () => {
              detailTarget.value = row
            },
          },
          [h('span', { class: 'comment-admin__text comment-admin__text--clamped' }, text || '（空评论）')],
        ),
      ])
    },
  },
  {
    title: '文章',
    key: 'article_title',
    minWidth: 160,
    render: (row: AdminCommentItem) => h('div', { class: 'comment-admin__article' }, [
      h('p', { class: 'comment-admin__article-title', title: row.article_title || '（文章已删除）' }, row.article_title || '（文章已删除）'),
      row.article_id
        ? h('a', {
            class: 'comment-admin__link',
            href: `/article/${row.article_id}`,
            target: '_blank',
            rel: 'noopener noreferrer',
          }, { default: () => '查看文章' })
        : null,
    ]),
  },
  {
    title: '用户',
    key: 'user_nickname',
    width: 150,
    render: (row: AdminCommentItem) => h('div', { class: 'comment-admin__user' }, [
      h('p', { class: 'comment-admin__nickname', title: row.user_nickname || '（未留下昵称）' }, row.user_nickname || '（未留下昵称）'),
      row.user_id
        ? h(
            'button',
            {
              type: 'button',
              class: 'comment-admin__uid-btn tabular-nums',
              title: `点击复制完整 ID：${row.user_id}`,
              'data-role': `comment-copy-uid-${row.id}`,
              onClick: () => void copyUserId(row.user_id!),
            },
            [
              h('span', null, shortId(row.user_id)),
              h(IconCopy, { size: 12, 'aria-hidden': 'true' }),
            ],
          )
        : null,
    ]),
  },
  {
    title: '时间',
    key: 'created_at',
    width: 148,
    render: (row: AdminCommentItem) => h('span', { class: 'comment-admin__time tabular-nums' }, formatDateTime(row.created_at)),
  },
  {
    title: '操作',
    key: 'actions',
    width: 112,
    render: (row: AdminCommentItem) => h(NSpace, { size: 4, align: 'center', wrap: false }, {
      default: () => [
        h(NButton, {
          size: 'tiny',
          type: 'error',
          tertiary: true,
          disabled: row.deleted || removing.value,
          onClick: () => confirmRemove([row.id!]),
        }, { default: () => '删除' }),
        h(
          NDropdown,
          {
            trigger: 'click',
            placement: 'bottom-end',
            options: moreOptionsFor(row),
            onSelect: (action: string | number) => handleMoreSelect(row, action),
          },
          {
            default: () =>
              h(
                NButton,
                {
                  size: 'tiny',
                  quaternary: true,
                  circle: true,
                  'aria-label': '更多处置操作',
                  'data-role': `comment-more-${row.id}`,
                },
                { icon: () => h(IconDots, { size: 15, 'aria-hidden': 'true' }) },
              ),
          },
        ),
      ],
    }),
  },
]

function onChecked(keys: Array<string | number>) {
  checkedKeys.value = keys.map(String)
}

onMounted(refresh)
</script>

<template>
  <div class="comment-admin">
    <NCard class="admin-card">
      <div class="comment-admin__toolbar">
        <div class="comment-admin__filters">
          <NInput
            v-model:value="keyword"
            class="comment-admin__field"
            placeholder="评论内容关键词"
            clearable
            data-role="comment-admin-keyword"
            @keyup.enter="search" />
          <NInput
            v-model:value="userInput"
            class="comment-admin__field"
            placeholder="用户 ID 或昵称"
            clearable
            data-role="comment-admin-user"
            @keyup.enter="search" />
          <NInput
            v-model:value="articleInput"
            class="comment-admin__field comment-admin__field--sm"
            placeholder="文章 ID"
            clearable
            data-role="comment-admin-article"
            @keyup.enter="search" />
          <NDatePicker
            v-model:value="range"
            class="comment-admin__field comment-admin__field--date"
            type="daterange"
            clearable
            data-role="comment-admin-range" />
          <NSelect
            v-model:value="status"
            class="comment-admin__field comment-admin__field--sm"
            :options="STATUS_OPTIONS"
            data-role="comment-admin-status" />
          <div class="comment-admin__filter-actions">
            <NButton type="primary" size="small" data-role="comment-admin-search" @click="search">查询</NButton>
            <NButton size="small" quaternary @click="reset">重置</NButton>
            <AdminInfoTip
              text="删除与作者在文章页删除走同一套级联逻辑（连同同根回复一起删除并扣减评论数），不可恢复；禁言仅限制发表评论与回复，封禁会立即踢下线并禁止登录。"
              label="评论处置规则说明"
              :max-width="320" />
          </div>
        </div>

        <div class="comment-admin__subbar">
          <div class="comment-admin__subbar-left">
            <NButton
              size="small"
              :type="checkedKeys.length === 0 ? 'default' : 'error'"
              :loading="removing"
              :disabled="checkedKeys.length === 0"
              data-role="comment-admin-batch-delete"
              @click="confirmRemove(checkedKeys)">
              批量删除（{{ checkedKeys.length }}）
            </NButton>
            <NButton size="small" quaternary :loading="loading" @click="refresh">刷新</NButton>
          </div>
          <span class="comment-admin__hint tabular-nums">
            本页 {{ rows.length }} 条{{ hasMore ? ' · 还有更多' : '' }}
          </span>
        </div>
      </div>

      <div v-if="loading && rows.length === 0" class="comment-admin__loading" data-role="comment-admin-loading">
        <NSpin size="small" />
      </div>

      <NDataTable
        v-else-if="rows.length > 0"
        :row-key="(row: AdminCommentItem) => row.id!"
        :columns="columns"
        :data="rows"
        :loading="loading"
        :checked-row-keys="checkedKeys"
        :scroll-x="890"
        :bordered="false"
        @update:checked-row-keys="onChecked" />

      <NEmpty v-else description="没有符合条件的评论" />

      <div v-if="rows.length > 0 || page > 1" class="comment-admin__pager">
        <NButton quaternary size="small" :disabled="page === 1" @click="changePage(page - 1)">上一页</NButton>
        <span class="comment-admin__hint tabular-nums">第 {{ page }} 页</span>
        <NButton quaternary size="small" :disabled="!hasMore" @click="changePage(page + 1)">下一页</NButton>
      </div>
    </NCard>

    <!-- 全文查看与闭环处置抽屉 -->
    <NDrawer
      :show="Boolean(detailTarget)"
      :width="480"
      placement="right"
      @update:show="(show: boolean) => { if (!show) detailTarget = null }">
      <NDrawerContent v-if="detailTarget" title="评论详情" closable>
        <div class="comment-detail">
          <div class="comment-detail__meta">
            <div class="comment-detail__meta-row">
              <span class="comment-detail__label">发布用户</span>
              <span>{{ detailTarget.user_nickname || '（未留下昵称）' }}</span>
              <span v-if="detailTarget.user_id" class="comment-detail__mono tabular-nums">{{ detailTarget.user_id }}</span>
            </div>
            <div class="comment-detail__meta-row">
              <span class="comment-detail__label">所属文章</span>
              <span>{{ detailTarget.article_title || '（文章已删除）' }}</span>
              <a
                v-if="detailTarget.article_id"
                class="comment-admin__link"
                :href="`/article/${detailTarget.article_id}`"
                target="_blank"
                rel="noopener noreferrer">
                打开文章
              </a>
            </div>
            <div class="comment-detail__meta-row">
              <span class="comment-detail__label">发布时间</span>
              <span class="tabular-nums">{{ formatDateTime(detailTarget.created_at) }}</span>
              <NTag v-if="detailTarget.deleted" size="small" :bordered="false">已删除</NTag>
            </div>
          </div>

          <div class="comment-detail__body" data-role="comment-detail-content">
            {{ detailTarget.content || '（空评论）' }}
          </div>
        </div>

        <template #footer>
          <NSpace justify="end">
            <NButton
              size="small"
              :disabled="!detailTarget.user_id"
              @click="openMute(detailTarget)">
              禁言用户
            </NButton>
            <NButton
              size="small"
              type="warning"
              tertiary
              :disabled="!detailTarget.user_id"
              @click="openBan(detailTarget)">
              封禁账号
            </NButton>
            <NButton
              size="small"
              type="error"
              :disabled="detailTarget.deleted || removing"
              @click="confirmRemove([detailTarget.id!])">
              删除评论
            </NButton>
          </NSpace>
        </template>
      </NDrawerContent>
    </NDrawer>

    <!-- 禁言 -->
    <NModal
      :show="Boolean(muteTarget)"
      preset="card"
      title="禁言评论发布人"
      style="width: min(460px, calc(100vw - 24px))"
      @update:show="(show: boolean) => { if (!show) muteTarget = null }">
      <NSpace vertical :size="12">
        <p class="comment-admin__hint">
          将对 {{ muteTarget?.user_nickname || muteTarget?.user_id }} 禁言：仅拦发表评论与回复，到期自动解除。
        </p>
        <NFormItem label="时长">
          <NSelect v-model:value="muteDays" :options="MUTE_DAYS_OPTIONS" />
        </NFormItem>
        <NFormItem label="理由（必填）">
          <NInput
            v-model:value="muteReason"
            type="textarea"
            :autosize="{ minRows: 2, maxRows: 4 }"
            placeholder="例如：连续发布广告评论"
            maxlength="200"
            show-count />
        </NFormItem>
        <div class="flex justify-end gap-3">
          <NButton @click="muteTarget = null">取消</NButton>
          <NButton type="primary" :loading="muting" @click="submitMute">确认禁言</NButton>
        </div>
      </NSpace>
    </NModal>

    <!-- 封禁 -->
    <NModal
      :show="Boolean(banTarget)"
      preset="card"
      title="封禁评论发布人"
      style="width: min(460px, calc(100vw - 24px))"
      @update:show="(show: boolean) => { if (!show) banTarget = null }">
      <NSpace vertical :size="12">
        <p class="comment-admin__danger-note">
          封禁会让该账号<strong>立即掉线且无法登录</strong>；若仅限制评论，请改用「禁言」。
        </p>
        <NFormItem label="理由（可选）">
          <NInput
            v-model:value="banReason"
            type="textarea"
            :autosize="{ minRows: 2, maxRows: 4 }"
            placeholder="例如：批量发布违法广告"
            maxlength="200"
            show-count />
        </NFormItem>
        <div class="flex justify-end gap-3">
          <NButton @click="banTarget = null">取消</NButton>
          <NButton type="error" :loading="banning" @click="submitBan">确认封禁</NButton>
        </div>
      </NSpace>
    </NModal>
  </div>
</template>

<style scoped>
.comment-admin {
  width: 100%;
  min-width: 0;
}

.comment-admin__toolbar {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.comment-admin__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.comment-admin__field {
  flex: 1 1 160px;
  min-width: 0;
  max-width: 220px;
}

.comment-admin__field--sm {
  flex: 0 1 136px;
  max-width: 160px;
}

.comment-admin__field--date {
  flex: 1 1 220px;
  max-width: 260px;
}

.comment-admin__filter-actions {
  display: flex;
  align-items: center;
  gap: 0.375rem;
}

.comment-admin__subbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.comment-admin__subbar-left {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.comment-admin__loading {
  display: flex;
  justify-content: center;
  padding: 2.5rem 0;
}

:deep(.comment-admin__content),
:deep(.comment-admin__article),
:deep(.comment-admin__user) {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  min-width: 0;
}

:deep(.comment-admin__text-btn) {
  display: block;
  width: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--color-ink);
  text-align: left;
  cursor: pointer;
}

:deep(.comment-admin__text) {
  margin: 0;
  font-size: 0.8125rem;
  line-height: 1.45;
  word-break: break-word;
}

:deep(.comment-admin__text--clamped) {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

:deep(.comment-admin__article-title),
:deep(.comment-admin__nickname) {
  margin: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.8125rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.comment-admin__uid-btn) {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  align-self: flex-start;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  cursor: pointer;
  transition: color var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  :deep(.comment-admin__uid-btn:hover) {
    color: var(--color-ink);
  }
}

:deep(.comment-admin__time) {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.comment-admin__hint {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

:deep(.comment-admin__link),
.comment-admin__link {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  text-decoration: underline;
  text-underline-offset: 2px;
}

.comment-admin__pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 0.5rem;
  margin-top: 0.75rem;
}

.comment-admin__danger-note {
  margin: 0;
  padding: 0.625rem 0.75rem;
  border: 1px solid var(--color-danger-line);
  border-radius: var(--radius-md);
  background: var(--color-danger-soft);
  color: var(--color-ink);
  font-size: 0.8125rem;
  line-height: 1.55;
}

.comment-detail {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.comment-detail__meta {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
  font-size: 0.8125rem;
}

.comment-detail__meta-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.comment-detail__label {
  min-width: 4rem;
  color: var(--color-ink-muted);
}

.comment-detail__mono {
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
}

.comment-detail__body {
  padding: 0.875rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  color: var(--color-ink);
  font-size: 0.875rem;
  line-height: 1.7;
  white-space: pre-wrap;
  word-break: break-word;
}

@media (max-width: 640px) {
  .comment-admin__field,
  .comment-admin__field--sm,
  .comment-admin__field--date {
    flex: 1 1 100%;
    max-width: 100%;
  }
}
</style>
