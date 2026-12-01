<script setup lang="ts">
/**
 * 全局通知管理（`/notifications`）：全宽单卡列表 + 480px 右侧抽屉发布。
 *
 * 取消原先永久 `l:9 / l:15` 左右分栏对表格造成的半屏挤压，让 1280px 视口下
 * 完整呈现通知标题、摘要、跳转链接、状态、创建时间与过期时间，零横向溢出。
 */
import { computed, h, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { Component } from 'vue'
import { IconAlertTriangle, IconBell, IconExternalLink, IconInfoCircle, IconSparkles } from '@tabler/icons-vue'
import {
  NButton,
  NCard,
  NDataTable,
  NDatePicker,
  NDrawer,
  NDrawerContent,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NPagination,
  NSelect,
  NSpace,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import type { SelectOption } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { createGlobalNotification, deleteGlobalNotifications, getGlobalNotifications } from '~/services/admin'
import type { GlobalNotifListItem } from '~/types/api'
import { formatDateTime } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loading = ref(true)
const submitting = ref(false)
const deletingIds = ref<Record<string, boolean>>({})
const drawerOpen = ref(false)
const page = ref(1)
const PAGE_SIZE = 10
const hasMore = ref(false)
const keyword = ref('')
const rows = ref<GlobalNotifListItem[]>([])

const pageCount = computed(() => (hasMore.value ? page.value + 1 : Math.max(1, page.value)))

interface NotifIconMeta {
  value: string
  label: string
  icon: Component
  tagType: 'info' | 'warning' | 'default' | 'success'
}

const ICON_OPTIONS: NotifIconMeta[] = [
  { value: 'info', label: '普通通知（info）', icon: IconInfoCircle, tagType: 'info' },
  { value: 'warning', label: '重要提醒（warning）', icon: IconAlertTriangle, tagType: 'warning' },
  { value: 'system', label: '系统公告（system）', icon: IconBell, tagType: 'default' },
  { value: 'activity', label: '活动通知（activity）', icon: IconSparkles, tagType: 'success' },
]

const iconSelectOptions: SelectOption[] = ICON_OPTIONS.map(item => ({
  label: item.label,
  value: item.value,
}))

function resolveIconMeta(value?: string | null): NotifIconMeta {
  return ICON_OPTIONS.find(item => item.value === value) ?? ICON_OPTIONS[0]!
}

function renderIconOption(option: SelectOption) {
  const meta = resolveIconMeta(String(option.value || 'info'))
  return h('span', { class: 'notif-icon-option' }, [
    h(meta.icon, { size: 15, 'aria-hidden': 'true' }),
    h('span', null, String(option.label ?? option.value ?? '')),
  ])
}

const form = reactive({
  title: '',
  content: '',
  icon: 'info',
  href: '',
  expire_time: null as number | null,
})

function resetForm() {
  Object.assign(form, {
    title: '',
    content: '',
    icon: 'info',
    href: '',
    expire_time: null,
  })
}

function openCreateDrawer() {
  resetForm()
  drawerOpen.value = true
}

function isDeleting(id: string): boolean {
  return Boolean(deletingIds.value[id])
}

function setDeleting(id: string, busy: boolean) {
  if (busy) {
    deletingIds.value = { ...deletingIds.value, [id]: true }
    return
  }
  const { [id]: _, ...rest } = deletingIds.value
  deletingIds.value = rest
}

function notifHrefOf(row: GlobalNotifListItem): string {
  // 契约字段历史拼写为 `herf`，同时兼容未来可能的 `href`。
  const candidate = row.herf || (row as { href?: string }).href || ''
  return String(candidate).trim()
}

function notifExpireOf(row: GlobalNotifListItem): string {
  const raw = (row as { expire_time?: string | null }).expire_time
  if (!raw) return '长期有效'
  const formatted = formatDateTime(raw)
  return formatted || '长期有效'
}

const columns = [
  {
    title: '通知内容',
    key: 'title',
    minWidth: 320,
    render: (row: GlobalNotifListItem) => {
      const meta = resolveIconMeta(row.icon)
      const link = notifHrefOf(row)
      return h('div', { class: 'notif-content-cell' }, [
        h('div', { class: 'notif-title-row' }, [
          h(
            NTag,
            { size: 'tiny', bordered: false, type: meta.tagType, class: 'notif-icon-badge' },
            {
              default: () =>
                h('span', { class: 'notif-icon-badge__inner' }, [
                  h(meta.icon, { size: 12, 'aria-hidden': 'true' }),
                  h('span', null, row.icon || 'info'),
                ]),
            },
          ),
          h('strong', { class: 'notif-title-text', title: row.title }, row.title || '（无标题）'),
        ]),
        row.content
          ? h('p', { class: 'notif-summary-text', title: row.content }, row.content)
          : null,
        link
          ? h(
              'a',
              {
                href: link,
                target: '_blank',
                rel: 'noopener noreferrer',
                class: 'notif-link-pill',
                title: link,
              },
              [
                h(IconExternalLink, { size: 12, 'aria-hidden': 'true' }),
                h('span', { class: 'notif-link-text' }, link),
              ],
            )
          : null,
      ])
    },
  },
  {
    title: '状态',
    key: 'is_read',
    width: 84,
    render: (row: GlobalNotifListItem) =>
      h(
        NTag,
        { size: 'small', bordered: false, type: row.is_read ? 'default' : 'success' },
        { default: () => (row.is_read ? '已读' : '未读') },
      ),
  },
  {
    title: '创建时间',
    key: 'create_at',
    width: 155,
    render: (row: GlobalNotifListItem) =>
      h('span', { class: 'text-xs tabular-nums' }, formatDateTime(row.create_at)),
  },
  {
    title: '过期时间',
    key: 'expire_time',
    width: 155,
    render: (row: GlobalNotifListItem) =>
      h('span', { class: 'text-xs muted tabular-nums' }, notifExpireOf(row)),
  },
  {
    title: '操作',
    key: 'actions',
    width: 90,
    render: (row: GlobalNotifListItem) =>
      h(
        NButton,
        {
          size: 'small',
          tertiary: true,
          type: 'error',
          loading: isDeleting(row.id),
          disabled: isDeleting(row.id),
          onClick: () => remove(row),
        },
        { default: () => '删除' },
      ),
  },
]

let refreshSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const data = await getGlobalNotifications({
      type: 2,
      page: page.value,
      limit: PAGE_SIZE,
      key: keyword.value.trim() || undefined,
    })
    if (seq !== refreshSeq) return
    rows.value = data.list || []
    hasMore.value = Boolean(data.has_more)
  } catch {
    if (seq === refreshSeq) message.error('全局通知加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function submit() {
  if (submitting.value) return
  if (!form.title.trim() || !form.content.trim()) {
    message.warning('标题和内容必填')
    return
  }

  dialog.warning({
    title: '确认发布全站通知',
    content: `通知「${form.title.trim()}」将推送给所有用户，请确认内容无误。`,
    positiveText: '确认发布',
    negativeText: '取消',
    async onPositiveClick() {
      submitting.value = true
      try {
        await createGlobalNotification({
          title: form.title.trim(),
          content: form.content.trim(),
          icon: form.icon.trim() || 'info',
          href: form.href.trim(),
          expire_time: form.expire_time ? new Date(form.expire_time).toISOString() : null,
          user_visible_rule: 1,
        })
        message.success('全局通知已发布')
        drawerOpen.value = false
        resetForm()
        if (page.value !== 1) {
          page.value = 1
        } else {
          await refresh()
        }
      } catch (error) {
        message.error(error instanceof Error ? error.message : '全局通知发布失败')
      } finally {
        submitting.value = false
      }
    },
  })
}

function remove(row: GlobalNotifListItem) {
  if (isDeleting(row.id)) return
  dialog.warning({
    title: '删除全局通知',
    content: `确认删除「${row.title}」？删除后读者将不再看到这条通知。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      setDeleting(row.id, true)
      try {
        await deleteGlobalNotifications([row.id])
        message.success('已删除')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `删除失败：${error.message}` : '删除失败，请稍后重试')
      } finally {
        setDeleting(row.id, false)
      }
    },
  })
}

watch(page, refresh)
watch(keyword, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    if (page.value !== 1) {
      page.value = 1
      return
    }
    void refresh()
  }, 300)
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
onMounted(refresh)
</script>

<template>
  <NCard class="admin-card">
    <template #header>
      <div class="notif-head">
        <div class="notif-head__title-line">
          <span class="notif-head__title">全局通知</span>
          <AdminInfoTip
            label="全局通知说明"
            text="全局通知将向全站用户推送，可设置跳转链接与过期时间；留空过期时间表示长期有效。"
          />
        </div>
        <NSpace :size="8">
          <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
          <NButton size="small" type="primary" data-role="notif-create-btn" @click="openCreateDrawer">
            发布通知
          </NButton>
        </NSpace>
      </div>
    </template>

    <div class="notif-toolbar">
      <NInput
        v-model:value="keyword"
        size="small"
        clearable
        placeholder="搜标题或内容关键词"
        class="notif-search"
      />
    </div>

    <NEmpty
      v-if="!loading && rows.length === 0"
      class="py-10"
      description="暂无全局通知"
    />
    <template v-else>
      <NDataTable
        :columns="columns"
        :data="rows"
        :loading="loading"
        :row-key="(row: GlobalNotifListItem) => row.id"
        :scroll-x="810"
        :bordered="false"
      />
      <div v-if="rows.length > 0 || page > 1" class="notif-pager">
        <NPagination v-model:page="page" :page-count="pageCount" />
      </div>
    </template>
  </NCard>

  <!-- 480px 右侧发布抽屉 -->
  <NDrawer v-model:show="drawerOpen" placement="right" style="width: min(480px, 100vw)">
    <NDrawerContent title="发布全局通知" closable>
      <NForm label-placement="top" :disabled="submitting">
        <NFormItem label="标题">
          <NInput
            v-model:value="form.title"
            placeholder="简短明了的通知标题"
            data-role="notif-title-input"
          />
        </NFormItem>

        <NFormItem label="图标">
          <NSelect
            v-model:value="form.icon"
            :options="iconSelectOptions"
            :render-label="renderIconOption"
            data-role="notif-icon-select"
          />
        </NFormItem>

        <NFormItem label="跳转地址（可选）">
          <NInput
            v-model:value="form.href"
            placeholder="例如 /articles/123 或 https://..."
          />
        </NFormItem>

        <NFormItem label="过期时间（可选）">
          <NDatePicker
            v-model:value="form.expire_time"
            type="datetime"
            clearable
            class="w-full"
            placeholder="留空表示长期有效"
          />
        </NFormItem>

        <NFormItem label="内容">
          <NInput
            v-model:value="form.content"
            type="textarea"
            :autosize="{ minRows: 5, maxRows: 10 }"
            placeholder="输入要推送给全站用户的正文内容"
            data-role="notif-content-input"
          />
        </NFormItem>
      </NForm>

      <template #footer>
        <NSpace justify="end">
          <NButton size="small" :disabled="submitting" @click="drawerOpen = false">取消</NButton>
          <NButton
            size="small"
            type="primary"
            :loading="submitting"
            :disabled="submitting"
            data-role="notif-submit-btn"
            @click="submit"
          >
            发布通知
          </NButton>
        </NSpace>
      </template>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.notif-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.notif-head__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.notif-head__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.notif-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.875rem;
}

.notif-search {
  width: 240px;
  max-width: 100%;
}

.notif-content-cell {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  min-width: 0;
}

.notif-title-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}

.notif-icon-badge {
  flex: 0 0 auto;
}

.notif-icon-badge__inner,
.notif-icon-option {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.notif-title-text {
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.notif-summary-text {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.5;
  word-break: break-word;
}

.notif-link-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  max-width: 100%;
  color: var(--color-link);
  font-size: 0.75rem;
  text-decoration: none;
}

@media (hover: hover) and (pointer: fine) {
  .notif-link-pill:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.notif-link-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.notif-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1rem;
}
</style>
