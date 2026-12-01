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
    render: row => h('div', { class: 'flex items-center gap-2' }, [
      h('span', { class: 'font-medium' }, row.name),
      row.enabled ? h(NTag, { type: 'success', size: 'small', bordered: false }, { default: () => '兼容兜底' }) : null,
    ]),
  },
  {
    title: '供应商',
    key: 'vendor',
    width: 150,
    render: row => vendorLabel(row.vendor),
  },
  {
    title: '模型',
    key: 'model',
    width: 200,
  },
  {
    title: '操作',
    key: 'actions',
    width: 220,
    render: row => h('div', { class: 'flex items-center gap-2' }, [
      h(
        NButton,
        {
          size: 'small',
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
        { size: 'small', ghost: true, disabled: busyId.value !== null, onClick: () => openEdit(row) },
        { default: () => '编辑' },
      ),
      h(
        NPopconfirm,
        { onPositiveClick: () => remove(row) },
        {
          trigger: () => h(NButton, { size: 'small', ghost: true, type: 'error', disabled: busyId.value !== null }, { default: () => '删除' }),
          default: () => '若该配置仍被下方模型档位引用，后端会拒绝删除。确定删掉这条配置？',
        },
      ),
    ]),
  },
])

onMounted(refresh)
</script>

<template>
  <div>
    <div class="mb-3 flex items-center justify-between">
      <div>
        <p class="m-0 font-medium">可用模型配置池</p>
        <p class="muted m-0 text-xs">
          可同时维护多家供应商的模型实例，供下方「模型档位」绑定为主模型或备用模型；「设为兜底」仅在 default 档位留空时生效
        </p>
      </div>
      <NButton type="primary" ghost @click="openCreate">添加模型实例</NButton>
    </div>

    <NDataTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :bordered="false"
      :scroll-x="820"
      :row-key="(row: AIProviderItem) => row.id"
    />

    <p v-if="!loading && !rows.length" class="admin-empty">还没有模型配置，请先添加至少一条模型实例</p>

    <AiProviderForm v-model:show="showForm" :vendors="vendors" :item="editing" @saved="refresh" />
  </div>
</template>
