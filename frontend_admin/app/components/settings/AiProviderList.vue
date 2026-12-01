<script setup lang="ts">
import { h } from 'vue'
import { NButton, NDataTable, NPopconfirm, NTag, useMessage } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { enableAiProvider, getAiProviders, getAiVendors, removeAiProvider } from '~/services/admin'
import type { AIProviderItem, VendorItem } from '~/types/api'
import { formatRuntimeConfigError } from '~/utils/runtimeConfigOwnership'
// 必须显式 import：components/ 下的子目录会带路径前缀注册成 `SettingsAiProviderForm`，
// 模板里写 `<AiProviderForm />` 解析不到。
import AiProviderForm from '~/components/settings/AiProviderForm.vue'

const emit = defineEmits<{
  changed: [items: AIProviderItem[]]
}>()

const message = useMessage()
const loading = ref(true)
const busyId = ref<string | null>(null)
const rows = ref<AIProviderItem[]>([])
const vendors = ref<VendorItem[]>([])
const showForm = ref(false)
const editing = ref<AIProviderItem | null>(null)

function vendorLabel(id: string): string {
  return vendors.value.find(vendor => vendor.id === id)?.name ?? id
}

async function refresh() {
  loading.value = true
  try {
    const [list, specs] = await Promise.all([getAiProviders(), getAiVendors()])
    rows.value = list
    vendors.value = specs
    emit('changed', list)
  } catch (error) {
    message.error(formatRuntimeConfigError(error, '模型配置加载失败'))
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = null
  showForm.value = true
}

function openEdit(row: AIProviderItem) {
  editing.value = row
  showForm.value = true
}

async function enable(row: AIProviderItem) {
  if (busyId.value !== null) return
  busyId.value = row.id
  try {
    await enableAiProvider(row.id)
    message.success(`已将「${row.name}」设为兼容兜底配置`)
    await refresh()
  } catch (error) {
    message.error(formatRuntimeConfigError(error, '启用失败'))
  } finally {
    busyId.value = null
  }
}

async function remove(row: AIProviderItem) {
  if (busyId.value !== null) return
  busyId.value = row.id
  try {
    await removeAiProvider(row.id)
    message.success('配置已删除')
    await refresh()
  } catch (error) {
    message.error(formatRuntimeConfigError(error, '删除失败'))
  } finally {
    busyId.value = null
  }
}

const columns = computed<DataTableColumns<AIProviderItem>>(() => [
  {
    title: '名称',
    key: 'name',
    minWidth: 160,
    ellipsis: { tooltip: true },
    render: row =>
      h('div', { class: 'flex min-w-0 items-center gap-1.5' }, [
        h('span', { class: 'truncate font-medium' }, row.name),
        row.enabled
          ? h(NTag, { type: 'success', size: 'small', bordered: false, class: 'flex-none' }, { default: () => '兜底' })
          : null,
      ]),
  },
  {
    title: '供应商',
    key: 'vendor',
    width: 128,
    ellipsis: { tooltip: true },
    render: row => vendorLabel(row.vendor),
  },
  {
    title: '模型',
    key: 'model',
    minWidth: 160,
    ellipsis: { tooltip: true },
  },
  {
    title: '操作',
    key: 'actions',
    width: 196,
    render: row =>
      h('div', { class: 'flex items-center gap-1.5 whitespace-nowrap' }, [
        h(
          NButton,
          {
            size: 'tiny',
            type: 'primary',
            ghost: true,
            loading: busyId.value === row.id,
            disabled: row.enabled || busyId.value !== null,
            onClick: () => enable(row),
          },
          { default: () => (row.enabled ? '兜底中' : '设为兜底') },
        ),
        h(
          NButton,
          { size: 'tiny', ghost: true, disabled: busyId.value !== null, onClick: () => openEdit(row) },
          { default: () => '编辑' },
        ),
        h(
          NPopconfirm,
          { onPositiveClick: () => remove(row) },
          {
            trigger: () =>
              h(
                NButton,
                { size: 'tiny', ghost: true, type: 'error', disabled: busyId.value !== null },
                { default: () => '删除' },
              ),
            default: () => '若该配置仍被下方模型档位引用，后端会拒绝删除。确定删掉这条配置？',
          },
        ),
      ]),
  },
])

defineExpose({ openCreate })

onMounted(refresh)
</script>

<template>
  <div class="ai-provider-list">
    <NDataTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :bordered="false"
      size="small"
      :row-key="(row: AIProviderItem) => row.id"
    />

    <p v-if="!loading && !rows.length" class="admin-empty">还没有模型配置，请先点击右上角「添加模型实例」</p>

    <AiProviderForm v-model:show="showForm" :vendors="vendors" :item="editing" @saved="refresh" />
  </div>
</template>

<style scoped>
.ai-provider-list {
  min-width: 0;
}
</style>
