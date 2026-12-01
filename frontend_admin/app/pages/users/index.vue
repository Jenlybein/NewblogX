<script setup lang="ts">
/**
 * 用户管理（管理员）：单卡 5 列零溢出 + 搜索/角色状态筛选/分页 + 行级忙碌隔离。
 *
 * 后端 `/users/admin/list` 支持 `page` / `limit` / `key`；角色与状态筛选在前端
 * 对齐补齐（选中角色或状态筛选时按最大页宽 100 拉取并本地筛选分页）。
 */
import { computed, h, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { IconDots } from '@tabler/icons-vue'
import {
  NButton,
  NCard,
  NDataTable,
  NDrawer,
  NDrawerContent,
  NDropdown,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NModal,
  NPagination,
  NSelect,
  NSpace,
  NTag,
  useDialog,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns, DropdownOption } from 'naive-ui'
import AdminAvatar from '~/components/admin/AdminAvatar.vue'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { createAdminUser, getAdminUsers, unmuteAdminUser, updateAdminUser } from '~/services/admin'
import type { UserListItem } from '~/types/api'
import { formatDateTime } from '~/utils/format'
import { contactText, loginPlaceText } from '~/utils/userContact'
import { muteStatusText } from '~/utils/mute'
import {
  ROLE_USER,
  STATUS_ACTIVE,
  STATUS_BANNED,
  roleLabel,
  roleOptions,
  statusLabel,
  statusOptions,
} from '~/utils/roles'

const message = useMessage()
const dialog = useDialog()
const auth = useAuthStore()

const loading = ref(true)
const saving = ref(false)
const creating = ref(false)
const mutatingIds = ref<Record<string, boolean>>({})
const rows = ref<UserListItem[]>([])
const serverTotal = ref(0)
const selected = ref<UserListItem | null>(null)
const createVisible = ref(false)
const editorOpen = ref(false)

const keyword = ref('')
const roleFilter = ref<number | null>(null)
const statusFilter = ref<number | 'muted' | null>(null)
const page = ref(1)
const pageSize = ref(20)

const statusFilterOptions = [
  ...statusOptions,
  { label: '禁言中', value: 'muted' as const },
]

const hasClientFilter = computed(() => roleFilter.value !== null || statusFilter.value !== null)

const filteredRows = computed(() => {
  if (!hasClientFilter.value) return rows.value
  return rows.value.filter((row) => {
    if (roleFilter.value !== null && row.role !== roleFilter.value) return false
    if (statusFilter.value === 'muted') {
      return muteStatusText(row.mute_until) !== ''
    }
    if (statusFilter.value !== null && row.status !== statusFilter.value) return false
    return true
  })
})

const displayRows = computed(() => {
  if (!hasClientFilter.value) return rows.value
  const start = (page.value - 1) * pageSize.value
  return filteredRows.value.slice(start, start + pageSize.value)
})

const displayTotal = computed(() => (hasClientFilter.value ? filteredRows.value.length : serverTotal.value))

const editForm = reactive({
  user_id: '',
  username: '',
  nickname: '',
  abstract: '',
  role: ROLE_USER,
  status: STATUS_ACTIVE,
})

const createForm = reactive({
  username: '',
  password: '',
  nickname: '',
  email: '',
})

const selfUserId = computed(() => String(auth.currentUser?.id ?? ''))

function isSelf(row: UserListItem): boolean {
  return Boolean(selfUserId.value) && String(row.id) === selfUserId.value
}

function isRowBusy(id: string): boolean {
  return Boolean(mutatingIds.value[id])
}

function setRowBusy(id: string, busy: boolean) {
  if (busy) {
    mutatingIds.value = { ...mutatingIds.value, [id]: true }
    return
  }
  const { [id]: _, ...rest } = mutatingIds.value
  mutatingIds.value = rest
}

function displayName(row: UserListItem): string {
  return row.nickname || row.username
}

function rowMenuOptions(row: UserListItem): DropdownOption[] {
  const self = isSelf(row)
  const muted = muteStatusText(row.mute_until) !== ''
  const options: DropdownOption[] = []
  if (muted) {
    options.push({
      label: '解除禁言',
      key: 'unmute',
      disabled: self,
    })
  }
  options.push(
    row.status === STATUS_BANNED
      ? { label: '解封账号', key: 'unban', disabled: self }
      : { label: '封禁账号', key: 'ban', disabled: self },
  )
  return options
}

function onRowMenuSelect(row: UserListItem, key: string | number) {
  if (key === 'unmute') {
    void confirmUnmute(row)
  } else if (key === 'ban') {
    confirmBan(row)
  } else if (key === 'unban') {
    confirmUnban(row)
  }
}

const columns: DataTableColumns<UserListItem> = [
  {
    title: '用户',
    key: 'name',
    minWidth: 210,
    render: row =>
      h('div', { class: 'admin-user-cell' }, [
        h(AdminAvatar, { src: row.avatar, name: displayName(row), size: 36 }),
        h('div', { class: 'admin-user-cell__text' }, [
          h('strong', { class: 'users-name-text', title: displayName(row) }, displayName(row)),
          h('span', { class: 'muted text-xs admin-user-cell__username', title: row.username }, row.username),
        ]),
      ]),
  },
  {
    title: '联系方式',
    key: 'contact',
    width: 175,
    render: row =>
      h('span', { class: 'users-contact-text', title: contactText(row) }, contactText(row)),
  },
  {
    title: '角色与状态',
    key: 'role_status',
    width: 165,
    render: (row) => {
      const muteText = muteStatusText(row.mute_until)
      return h('div', { class: 'users-badge-stack' }, [
        h(NSpace, { size: 4, wrap: true }, {
          default: () => [
            h(NTag, { size: 'small', bordered: false }, { default: () => roleLabel(row.role) }),
            h(
              NTag,
              { size: 'small', bordered: false, type: row.status === 2 || row.status === 3 ? 'error' : 'success' },
              { default: () => statusLabel(row.status) },
            ),
          ],
        }),
        muteText
          ? h(
              NTag,
              { size: 'tiny', type: 'warning', bordered: false, title: muteText },
              { default: () => muteText },
            )
          : null,
      ])
    },
  },
  {
    title: '最近登录',
    key: 'last_login_at',
    width: 180,
    render: row =>
      h('div', { class: 'users-login-cell' }, [
        h('span', { class: 'text-xs tabular-nums' }, formatDateTime(row.last_login_at)),
        h('span', { class: 'users-login-sub', title: loginPlaceText(row) }, loginPlaceText(row)),
      ]),
  },
  {
    title: '操作',
    key: 'action',
    width: 145,
    render: (row) => {
      const busy = isRowBusy(row.id)
      return h(NSpace, { size: 6, justify: 'end', wrap: false }, {
        default: () => [
          h(
            NButton,
            {
              size: 'small',
              tertiary: true,
              disabled: busy,
              onClick: () => openEditor(row),
            },
            { default: () => '编辑' },
          ),
          h(
            NDropdown,
            {
              trigger: 'click',
              options: rowMenuOptions(row),
              disabled: busy || isSelf(row),
              onSelect: (key: string | number) => onRowMenuSelect(row, key),
            },
            {
              default: () =>
                h(
                  NButton,
                  {
                    size: 'small',
                    quaternary: true,
                    loading: busy,
                    disabled: busy || isSelf(row),
                    title: isSelf(row) ? '不能改自己的账号状态' : '更多操作',
                    'aria-label': `更多操作 ${displayName(row)}`,
                  },
                  { icon: () => h(IconDots, { size: 16 }) },
                ),
            },
          ),
        ],
      })
    },
  },
]

function openEditor(row: UserListItem) {
  selected.value = row
  editForm.user_id = row.id
  editForm.username = row.username
  editForm.nickname = row.nickname
  editForm.abstract = row.abstract || ''
  editForm.role = row.role || ROLE_USER
  editForm.status = row.status || STATUS_ACTIVE
  editorOpen.value = true
}

function closeEditor() {
  editorOpen.value = false
  selected.value = null
}

let refreshSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null

async function refresh() {
  const seq = ++refreshSeq
  loading.value = true
  try {
    const query = hasClientFilter.value
      ? { page: 1, limit: 100, key: keyword.value.trim() || undefined }
      : { page: page.value, limit: pageSize.value, key: keyword.value.trim() || undefined }
    const data = await getAdminUsers(query)
    if (seq !== refreshSeq) return
    rows.value = data.list
    serverTotal.value = data.count
  } catch {
    if (seq === refreshSeq) message.error('用户列表加载失败')
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function resetFilters() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  keyword.value = ''
  roleFilter.value = null
  statusFilter.value = null
  if (page.value !== 1) {
    page.value = 1
    return
  }
  void refresh()
}

async function saveUser() {
  if (!editForm.user_id || saving.value) return
  saving.value = true
  try {
    await updateAdminUser({
      user_id: editForm.user_id,
      username: editForm.username || null,
      nickname: editForm.nickname || null,
      abstract: editForm.abstract || null,
      role: editForm.role,
      status: editForm.status,
    })
    message.success('用户信息已保存')
    closeEditor()
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `保存失败：${error.message}` : '保存失败，请稍后重试')
  } finally {
    saving.value = false
  }
}

function removeAvatar() {
  if (!selected.value || saving.value) return
  const target = selected.value
  dialog.warning({
    title: '删除用户头像',
    content: `确认删除「${displayName(target)}」的头像？删除后将立即生效并回退到首字母头像。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      saving.value = true
      try {
        await updateAdminUser({ user_id: target.id, avatar_image_id: '' })
        message.success('头像已删除')
        await refresh()
        const fresh = rows.value.find(item => item.id === selected.value?.id)
        if (fresh) selected.value = fresh
      } catch (error) {
        message.error(error instanceof Error ? `删除头像失败：${error.message}` : '删除头像失败，请稍后重试')
      } finally {
        saving.value = false
      }
    },
  })
}

async function applyStatus(row: UserListItem, status: number, successText: string) {
  if (isRowBusy(row.id)) return
  setRowBusy(row.id, true)
  try {
    await updateAdminUser({ user_id: row.id, status })
    message.success(successText)
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `${successText}失败：${error.message}` : '操作失败，请稍后重试')
  } finally {
    setRowBusy(row.id, false)
  }
}

function confirmBan(row: UserListItem) {
  dialog.warning({
    title: '封禁账号',
    content: `确认封禁「${displayName(row)}」？封禁后该用户的全部登录会话会被立即吊销，且不能自助解封。`,
    positiveText: '封禁',
    negativeText: '取消',
    async onPositiveClick() {
      await applyStatus(row, STATUS_BANNED, '账号已封禁')
    },
  })
}

function confirmUnban(row: UserListItem) {
  dialog.info({
    title: '解封账号',
    content: `确认解封「${displayName(row)}」？解封后账号恢复正常，可以重新登录。`,
    positiveText: '解封',
    negativeText: '取消',
    async onPositiveClick() {
      await applyStatus(row, STATUS_ACTIVE, '账号已解封')
    },
  })
}

async function confirmUnmute(row: UserListItem) {
  dialog.warning({
    title: '解除禁言',
    content: `确认解除「${displayName(row)}」的禁言？解除后该用户立刻可以发文 / 评论 / 私信。`,
    positiveText: '解除禁言',
    negativeText: '取消',
    async onPositiveClick() {
      if (isRowBusy(row.id)) return
      setRowBusy(row.id, true)
      try {
        await unmuteAdminUser(row.id)
        message.success('已解除禁言')
        await refresh()
      } catch (error) {
        message.error(error instanceof Error ? `解除禁言失败：${error.message}` : '解除禁言失败，请稍后重试')
      } finally {
        setRowBusy(row.id, false)
      }
    },
  })
}

async function submitCreate() {
  if (creating.value) return
  if (!createForm.username || !createForm.password) {
    message.warning('请输入用户名和密码')
    return
  }

  creating.value = true
  try {
    await createAdminUser({
      username: createForm.username,
      password: createForm.password,
      nickname: createForm.nickname || null,
      email: createForm.email || null,
    })
    message.success('用户已创建')
    createVisible.value = false
    Object.assign(createForm, { username: '', password: '', nickname: '', email: '' })
    await refresh()
  } catch (error) {
    message.error(error instanceof Error ? `创建失败：${error.message}` : '创建失败，请稍后重试')
  } finally {
    creating.value = false
  }
}

watch([page, pageSize], () => {
  if (!hasClientFilter.value) {
    void refresh()
  }
})
watch([roleFilter, statusFilter], () => {
  page.value = 1
  void refresh()
})
watch(keyword, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    if (page.value !== 1) {
      page.value = 1
      if (hasClientFilter.value) void refresh()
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
      <div class="users-head">
        <div class="users-head__title-line">
          <span class="users-head__title">用户管理</span>
          <AdminInfoTip
            label="账号管理说明"
            text="不能修改当前登录管理员自身的角色或状态；修改角色与状态会立即吊销目标用户的全部登录会话。"
          />
          <NTag size="small" :bordered="false" class="tabular-nums">共 {{ displayTotal }} 人</NTag>
        </div>
        <NSpace :size="8">
          <NButton size="small" secondary :loading="loading" @click="refresh">刷新</NButton>
          <NButton size="small" type="primary" @click="createVisible = true">新建用户</NButton>
        </NSpace>
      </div>
    </template>

    <div class="users-filters">
      <NInput
        v-model:value="keyword"
        size="small"
        clearable
        placeholder="搜用户名 / 昵称"
        class="users-filter-search"
        data-role="users-search"
      />
      <NSelect
        v-model:value="roleFilter"
        :options="roleOptions"
        size="small"
        clearable
        placeholder="全部角色"
        class="users-filter-select"
        data-role="users-role-filter"
      />
      <NSelect
        v-model:value="statusFilter"
        :options="statusFilterOptions"
        size="small"
        clearable
        placeholder="全部状态"
        class="users-filter-select"
        data-role="users-status-filter"
      />
      <NButton
        v-if="keyword || roleFilter !== null || statusFilter !== null"
        size="small"
        quaternary
        @click="resetFilters"
      >
        重置
      </NButton>
    </div>

    <NEmpty
      v-if="!loading && displayRows.length === 0"
      class="py-10"
      description="没有符合条件的用户"
    />
    <template v-else>
      <NDataTable
        :columns="columns"
        :data="displayRows"
        :loading="loading"
        :bordered="false"
        :scroll-x="875"
        :row-key="(row: UserListItem) => row.id"
      />
      <div v-if="displayTotal > 0" class="users-pager">
        <NPagination
          v-model:page="page"
          v-model:page-size="pageSize"
          :item-count="displayTotal"
          :page-sizes="[10, 20, 50]"
          show-size-picker
        />
      </div>
    </template>
  </NCard>

  <!-- 资料编辑抽屉：去掉上方重复的只读简介，只在表单中保留可编辑简介 -->
  <NDrawer v-model:show="editorOpen" style="width: min(440px, 100vw)" placement="right">
    <NDrawerContent title="用户资料" closable @close="closeEditor">
      <div v-if="selected" class="admin-detail-block" data-role="user-detail-block">
        <div class="admin-detail-row">
          <span class="admin-detail-label">手机号</span>
          <span data-role="user-detail-phone">{{ selected.phone || '未绑定' }}</span>
        </div>
        <div class="admin-detail-row">
          <span class="admin-detail-label">邮箱</span>
          <span data-role="user-detail-email">{{ selected.email || '未绑定' }}</span>
        </div>
        <div class="admin-detail-row">
          <span class="admin-detail-label">注册时间</span>
          <span data-role="user-detail-created">{{ formatDateTime(selected.created_at) }}</span>
        </div>
        <div class="admin-detail-row">
          <span class="admin-detail-label">最近登录</span>
          <span data-role="user-detail-last-login">{{ formatDateTime(selected.last_login_at) }}</span>
        </div>
        <div class="admin-detail-row">
          <span class="admin-detail-label">登录地点</span>
          <span data-role="user-detail-addr">{{ loginPlaceText(selected) }}</span>
        </div>
      </div>

      <NForm label-placement="top" class="admin-field-form">
        <NFormItem label="头像">
          <div class="user-avatar-edit" data-role="user-avatar-edit">
            <AdminAvatar :src="selected?.avatar" :name="selected ? displayName(selected) : ''" :size="56" />
            <div class="user-avatar-edit__actions">
              <NButton
                size="small"
                :disabled="!selected?.avatar || saving"
                data-role="user-avatar-remove"
                @click="removeAvatar"
              >
                删除头像
              </NButton>
              <p class="muted text-xs">{{ selected?.avatar ? '删除后回退到首字母头像。' : '当前没有头像。' }}</p>
            </div>
          </div>
        </NFormItem>
        <NFormItem label="用户名">
          <NInput v-model:value="editForm.username" />
        </NFormItem>
        <NFormItem label="昵称">
          <NInput v-model:value="editForm.nickname" />
        </NFormItem>
        <NFormItem label="简介">
          <NInput
            v-model:value="editForm.abstract"
            type="textarea"
            :autosize="{ minRows: 3, maxRows: 7 }"
          />
        </NFormItem>
        <NFormItem label="角色">
          <NSelect
            v-model:value="editForm.role"
            :options="roleOptions"
            :disabled="Boolean(selected && isSelf(selected))"
          />
        </NFormItem>
        <NFormItem label="状态">
          <NSelect
            v-model:value="editForm.status"
            :options="statusOptions"
            :disabled="Boolean(selected && isSelf(selected))"
          />
        </NFormItem>
        <p v-if="selected && isSelf(selected)" class="muted text-xs">
          这是你自己的账号：不允许修改自己的角色与状态。
        </p>
      </NForm>

      <template #footer>
        <NSpace justify="end">
          <NButton :disabled="saving" @click="closeEditor">取消</NButton>
          <NButton type="primary" :loading="saving" @click="saveUser">保存变更</NButton>
        </NSpace>
      </template>
    </NDrawerContent>
  </NDrawer>

  <NModal v-model:show="createVisible" preset="card" style="width: min(480px, 94vw)" title="新建用户">
    <NForm label-placement="top" class="admin-field-form" :disabled="creating">
      <NFormItem label="用户名"><NInput v-model:value="createForm.username" /></NFormItem>
      <NFormItem label="密码">
        <NInput v-model:value="createForm.password" type="password" show-password-on="click" />
      </NFormItem>
      <NFormItem label="昵称"><NInput v-model:value="createForm.nickname" /></NFormItem>
      <NFormItem label="邮箱"><NInput v-model:value="createForm.email" /></NFormItem>
      <div class="flex justify-end gap-3">
        <NButton :disabled="creating" @click="createVisible = false">取消</NButton>
        <NButton type="primary" :loading="creating" :disabled="creating" @click="submitCreate">创建</NButton>
      </div>
    </NForm>
  </NModal>
</template>

<style scoped>
.users-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.users-head__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.users-head__title {
  color: var(--color-ink);
  font-size: 1rem;
  font-weight: 600;
}

.users-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.875rem;
}

.users-filter-search {
  width: 220px;
  max-width: 100%;
}

.users-filter-select {
  width: 140px;
  max-width: 100%;
}

.users-name-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.users-contact-text {
  display: block;
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.users-badge-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.25rem;
}

.users-login-cell {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  min-width: 0;
}

.users-login-sub {
  overflow: hidden;
  color: var(--color-ink-muted);
  font-size: 0.6875rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.users-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1rem;
}
</style>
