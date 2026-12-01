<script setup lang="ts">
import { computed, h, ref } from 'vue'
import {
  NButton,
  NCard,
  NDataTable,
  NDivider,
  NDynamicTags,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSelect,
  NSwitch,
  NTag,
  useMessage,
} from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import { probeImageStyles } from '~/services/admin'
import type { StyleProbeItem } from '~/types/api'

const message = useMessage()
const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('storage', {
  loadErrorMessage: '对象存储配置加载失败',
  saveSuccessMessage: '对象存储配置已保存，下一次请求即生效',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)

// 七牛的区域代号由上传 SDK（qiniu-js）直接消费，必须是这几个固定值。
// 后端只是把它原样回传给前端，不参与校验——所以选错不会报错，只会传不动。
const regionOptions = [
  { label: '华东（z0）', value: 'z0' },
  { label: '华北（z1）', value: 'z1' },
  { label: '华南（z2）', value: 'z2' },
  { label: '北美（na0）', value: 'na0' },
  { label: '东南亚（as0）', value: 'as0' },
  { label: '华东-浙江2（cn-east-2）', value: 'cn-east-2' },
]

// 样式分隔符必须与七牛控制台的「访问设置」一致。
// 这里只给已经确认不会破坏 URL 结构的几种（后端也会拒掉其余写法）。
const delimiterOptions = [
  { label: '-（七牛默认）', value: '-' },
  { label: '_', value: '_' },
  { label: '!', value: '!' },
  { label: '~', value: '~' },
  { label: '.', value: '.' },
]

// —— 探活 ——
const probing = ref(false)
const probeKey = ref('')
const probeRows = ref<StyleProbeItem[]>([])

/** 把字节数变成人看的体积。 */
function formatSize(bytes: number) {
  if (bytes >= 1024 * 1024) {
    return `${(bytes / 1024 / 1024).toFixed(2)} MB`
  }
  if (bytes >= 1024) {
    return `${(bytes / 1024).toFixed(0)} KB`
  }
  return `${bytes} B`
}

/** 探活结果表：槽位 / 样式名 / 状态码 / 体积。 */
const probeColumns: DataTableColumns<StyleProbeItem> = [
  { title: '槽位', key: 'tier', width: 100 },
  { title: '样式名', key: 'style_name', width: 130, render: row => row.style_name || '（原图）' },
  {
    title: '状态',
    key: 'status',
    width: 140,
    render: (row) => {
      if (row.error) {
        return h(NTag, { type: 'error', size: 'small' }, { default: () => row.error })
      }
      const ok = row.status >= 200 && row.status < 300
      return h(NTag, { type: ok ? 'success' : 'error', size: 'small' }, { default: () => String(row.status) })
    },
  },
  {
    title: '体积',
    key: 'size',
    width: 120,
    render: row => (row.size > 0 ? formatSize(row.size) : '-'),
  },
]

/**
 * 探活：对同一张图分别请求原图与四档样式，把状态码与体积并排显示。
 */
async function probe() {
  probing.value = true
  try {
    const result = await probeImageStyles(probeKey.value || undefined)
    probeRows.value = result.items
    probeKey.value = result.object_key
    const failed = result.items.filter(item => item.error || item.status < 200 || item.status >= 300)
    if (failed.length === 0) {
      message.success('探活通过：原图与四档样式都可访问')
    } else {
      message.warning(`有 ${failed.length} 项不可访问，检查样式名是否与七牛控制台一致`)
    }
  } catch {
    message.error('探活失败：请确认对象存储已启用且填好了访问域名')
  } finally {
    probing.value = false
  }
}
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">存储与上传</span>
            <AdminInfoTip
              text="七牛云是图片上传的唯一落地方式；关闭后上传接口直接返回未启用，不会退化到本地磁盘（容器重建会丢数据）。"
            />
          </div>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用七牛云存储</span>
            <NSwitch
              v-model:value="config.enable"
              aria-label="启用七牛云存储"
              data-role="storage-enable"
            />
          </div>
        </template>

        <div class="storage-grid">
          <NFormItem label="AccessKey">
            <NInput
              v-model:value="config.access_key"
              class="admin-field--secret"
              placeholder="七牛云密钥管理里的 AK"
            />
          </NFormItem>
          <NFormItem label="SecretKey">
            <NInput
              v-model:value="config.secret_key"
              class="admin-field--secret"
              type="password"
              show-password-on="click"
              placeholder="留 ****** 表示不修改"
            />
          </NFormItem>
          <NFormItem label="Bucket">
            <NInput
              v-model:value="config.bucket"
              class="admin-field--key"
              placeholder="存储空间名称"
            />
          </NFormItem>
          <NFormItem label="访问域名">
            <NInput
              v-model:value="config.uri"
              class="admin-field--url"
              placeholder="https://cdn.yourdomain.com（含协议头）"
            />
          </NFormItem>
          <NFormItem label="存储区域">
            <NSelect
              v-model:value="config.region"
              class="admin-field--select"
              :options="regionOptions"
            />
          </NFormItem>
          <NFormItem>
            <template #label>
              <span class="field-label-inline">
                <span>对象 key 前缀</span>
                <AdminInfoTip
                  text="用于从图片 URL 反解出对象名并维护文章的图片引用关系；修改前缀会导致已有图片的引用关系失配。"
                />
              </span>
            </template>
            <NInput
              v-model:value="config.prefix"
              class="admin-field--key"
              placeholder="myblogx"
            />
          </NFormItem>
          <NFormItem label="单图大小上限（MB）">
            <NInputNumber
              v-model:value="config.size"
              class="admin-field--number"
              :min="1"
              :max="100"
            />
          </NFormItem>
          <NFormItem label="上传凭证有效期（秒）">
            <NInputNumber
              v-model:value="config.expiry"
              class="admin-field--number"
              :min="60"
            />
          </NFormItem>
        </div>

        <NFormItem class="storage-full">
          <template #label>
            <span class="field-label-inline">
              <span>上传回调地址</span>
              <AdminInfoTip text="留空表示不启用上传回调。" />
            </span>
          </template>
          <NInput
            v-model:value="config.callback_url"
            class="admin-field--url"
            placeholder="留空不启用，例如 https://api.yourdomain.com/..."
          />
        </NFormItem>

        <NFormItem label="允许上传的文件后缀" class="storage-full">
          <NDynamicTags v-model:value="config.whitelist" />
        </NFormItem>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">图片展示样式</span>
            <AdminInfoTip
              text="样式名须与七牛控制台「多媒体样式」完全一致，留空表示该档使用原图。填错不会回退原图而会 404；库里只存原图地址，清空即可恢复原图。"
            />
          </div>
        </template>

        <div class="storage-grid">
          <NFormItem label="封面样式">
            <NInput v-model:value="config.image_style_cover" class="admin-field--key" placeholder="cover" />
          </NFormItem>
          <NFormItem label="头像样式">
            <NInput v-model:value="config.image_style_avatar" class="admin-field--key" placeholder="avatar" />
          </NFormItem>
          <NFormItem label="正文样式">
            <NInput v-model:value="config.image_style_content" class="admin-field--key" placeholder="content" />
          </NFormItem>
          <NFormItem label="私信样式">
            <NInput v-model:value="config.image_style_chat" class="admin-field--key" placeholder="chat" />
          </NFormItem>
          <NFormItem label="样式分隔符">
            <NSelect
              v-model:value="config.style_delimiter"
              class="admin-field--select"
              :options="delimiterOptions"
            />
          </NFormItem>
          <NFormItem label="下载签名有效期（秒）">
            <NInputNumber
              v-model:value="config.download_expiry"
              class="admin-field--number"
              :min="60"
              :max="604800"
            />
          </NFormItem>
        </div>

        <SettingRow
          label="私有空间"
          tip="开启后所有图片访问地址均需携带签名。"
          :bordered="false"
        >
          <NSwitch v-model:value="config.private_read" aria-label="私有空间" />
        </SettingRow>

        <NDivider class="!my-3" />

        <div class="storage-probe">
          <div class="storage-probe__head">
            <span class="storage-probe__title">样式探活检测</span>
            <AdminInfoTip
              text="对同一张图分别请求原图与四档样式，并排展示状态码与体积；对象 key 留空时默认取图库最新一张图。探活检测读取后端已保存的配置。"
            />
            <span
              v-if="hasUnsavedChanges"
              class="storage-probe__unsaved"
              data-role="probe-unsaved-notice"
            >
              当前有未保存改动，探活将检测已保存配置
            </span>
          </div>

          <div class="storage-probe__bar">
            <NInput
              v-model:value="probeKey"
              class="admin-field--url storage-probe__input"
              placeholder="对象 key（留空用最新一张图）"
            />
            <NButton :loading="probing" data-role="storage-probe-btn" @click="probe">
              探活检测
            </NButton>
          </div>

          <NDataTable
            v-if="probeRows.length > 0"
            :columns="probeColumns"
            :data="probeRows"
            :row-key="(row: StyleProbeItem) => row.tier"
            size="small"
            class="mt-3"
          />
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">图片内容审核</span>
            <AdminInfoTip
              text="未通过审核的图片不会展示给普通读者（管理员可预览以便审图）；超时会转入人工队列，不会自动放行。"
            />
          </div>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用图片审核</span>
            <NSwitch
              v-model:value="config.audit_enabled"
              aria-label="启用图片审核"
              data-role="storage-audit-enable"
            />
          </div>
        </template>

        <SettingRow
          label="超时转人工时限（秒）"
          tip="自动审核超过该时限仍未出结论时自动转入人工队列。"
        >
          <NInputNumber
            v-model:value="config.audit_timeout_seconds"
            class="admin-field--number"
            :min="5"
            :max="3600"
            :disabled="!config.audit_enabled"
            data-role="storage-audit-timeout"
          />
        </SettingRow>

        <SettingRow
          label="违规立即删除存储对象"
          tip="判定违规时立即从七牛云删除该存储对象，同图将永久拒收。"
        >
          <NSwitch
            v-model:value="config.audit_auto_delete_block"
            :disabled="!config.audit_enabled"
            aria-label="判定违规时立即删除存储对象"
            data-role="storage-audit-auto-delete"
          />
        </SettingRow>

        <SettingRow
          label="展示闸门"
          tip="关闭后未过审图片也可展示，仅用于审核链路故障时的紧急放行。"
          :bordered="false"
        >
          <NSwitch
            v-model:value="config.audit_gate_enabled"
            :disabled="!config.audit_enabled"
            aria-label="展示闸门"
            data-role="storage-audit-gate"
          />
        </SettingRow>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">
          保存存储配置
        </NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">
      {{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}
    </div>
  </div>
</template>

<style scoped>
.card-head {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.card-head__title {
  color: var(--color-ink);
  font-weight: 600;
}

.card-master-switch {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.card-master-switch__label {
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
}

.storage-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.storage-grid :deep(.admin-field--secret),
.storage-grid :deep(.admin-field--key),
.storage-grid :deep(.admin-field--url),
.storage-grid :deep(.admin-field--select),
.storage-grid :deep(.admin-field--number),
.storage-full :deep(.admin-field--url) {
  width: 100%;
  max-width: 100%;
}

.field-label-inline {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.storage-probe__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem 0.5rem;
  margin-bottom: 0.625rem;
}

.storage-probe__title {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
}

.storage-probe__unsaved {
  border: 1px solid var(--color-danger-line);
  border-radius: var(--radius-pill);
  background: var(--color-danger-soft);
  padding: 0.125rem 0.5rem;
  color: var(--color-danger-ink);
  font-size: 0.75rem;
  line-height: 1.4;
}

.storage-probe__bar {
  display: flex;
  align-items: center;
  gap: 0.625rem;
}

.storage-probe__input {
  flex: 1 1 auto;
  max-width: 100%;
}

.settings-footer {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.settings-dirty-hint {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

@media (max-width: 640px) {
  .storage-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .storage-probe__bar {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
