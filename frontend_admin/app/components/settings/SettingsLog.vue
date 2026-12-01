<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  NButton,
  NCard,
  NDivider,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSelect,
  NSwitch,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('log', {
  loadErrorMessage: '日志配置加载失败',
  saveSuccessMessage: '日志配置已保存；级别即时生效，其余项下一次请求生效',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)

// 与 logrus 的级别名一致。写错不会报错，后端会静默退回 info——
// 所以这里给下拉而不是自由输入。
const levelOptions = ['trace', 'debug', 'info', 'warn', 'error'].map(v => ({ label: v, value: v }))
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="运行与查询" size="small">
        <SettingRow label="记录请求访问日志" :bordered="false">
          <NSwitch v-model:value="config.request_log_enabled" aria-label="记录请求访问日志" />
        </SettingRow>

        <NDivider class="!my-3" />

        <div class="log-grid-3">
          <NFormItem label="日志级别">
            <NSelect
              v-model:value="config.level"
              class="admin-field--select"
              :options="levelOptions"
            />
          </NFormItem>
          <NFormItem label="查询默认条数">
            <NInputNumber
              v-model:value="config.query_default_limit"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="查询最大条数">
            <NInputNumber
              v-model:value="config.query_max_limit"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="card-head__title">错误日志采集</span>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">采集调用栈</span>
            <NSwitch
              v-model:value="config.error.capture_stack"
              aria-label="采集调用栈"
              data-role="log-error-enable"
            />
          </div>
        </template>

        <div class="log-grid-3">
          <NFormItem label="采集最低级别">
            <NSelect
              v-model:value="config.error.capture_min_level"
              class="admin-field--select"
              :options="levelOptions"
              :disabled="!config.error.capture_stack"
              data-role="log-error-min-level"
            />
          </NFormItem>
          <NFormItem label="调用栈最大字节数">
            <NInputNumber
              v-model:value="config.error.stack_max_bytes"
              class="admin-field--number"
              :min="0"
              :disabled="!config.error.capture_stack"
              data-role="log-error-stack-bytes"
            />
          </NFormItem>
          <NFormItem label="错误链追溯深度">
            <NInputNumber
              v-model:value="config.error.cause_chain_depth"
              class="admin-field--number"
              :min="0"
              :disabled="!config.error.capture_stack"
              data-role="log-error-chain-depth"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="card-head__title">链路追踪</span>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用 trace_id</span>
            <NSwitch
              v-model:value="config.trace.enabled"
              aria-label="启用 trace_id"
              data-role="log-trace-enable"
            />
          </div>
        </template>

        <SettingRow label="request_id 与 trace_id 同值">
          <NSwitch
            v-model:value="config.trace.request_id_equals_trace_id"
            :disabled="!config.trace.enabled"
            aria-label="request_id 与 trace_id 同值"
            data-role="log-trace-same-id"
          />
        </SettingRow>

        <SettingRow label="从网关继承 trace_id" :bordered="false">
          <NSwitch
            v-model:value="config.trace.inherit_from_gateway"
            :disabled="!config.trace.enabled"
            aria-label="从网关继承 trace_id"
            data-role="log-trace-inherit"
          />
        </SettingRow>

        <NFormItem label="网关头取用顺序" class="mt-3 log-full">
          <NInput
            v-model:value="config.trace.gateway_header_priority"
            class="admin-field--long"
            :disabled="!config.trace.enabled"
            placeholder="多个头名用逗号分隔"
            data-role="log-trace-headers"
          />
        </NFormItem>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="card-head__title">本地日志清理</span>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用清理任务</span>
            <NSwitch
              v-model:value="config.cleanup.enabled"
              aria-label="启用清理任务"
              data-role="log-cleanup-enable"
            />
          </div>
        </template>

        <div class="log-grid-2">
          <NFormItem label="保留天数">
            <NInputNumber
              v-model:value="config.cleanup.retention_days"
              class="admin-field--number"
              :min="1"
              :disabled="!config.cleanup.enabled"
              data-role="log-cleanup-days"
            />
          </NFormItem>
          <NFormItem label="执行时刻">
            <NInput
              v-model:value="config.cleanup.run_at"
              class="admin-field--key"
              placeholder="03:30"
              :disabled="!config.cleanup.enabled"
              data-role="log-cleanup-run-at"
            />
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer mb-4">
        <NButton type="primary" :loading="saving" @click="save">保存日志配置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>

      <section class="log-process-strip" data-role="log-process-strip">
        <div class="log-process-strip__head">
          <span class="log-process-strip__title">进程级参数（只读）</span>
          <AdminInfoTip
            text="这四项由部署时的配置文件与启动参数决定，在网页端无法修改（保存时后端会自动覆盖回当前运行值），避免误配导致错误日志丢失。"
          />
        </div>
        <dl class="log-process-strip__grid">
          <div class="log-process-strip__item">
            <dt>服务名</dt>
            <dd>{{ config.app || '由启动参数决定' }}</dd>
          </div>
          <div class="log-process-strip__item">
            <dt>日志目录</dt>
            <dd>{{ config.dir || '由启动参数决定' }}</dd>
          </div>
          <div class="log-process-strip__item">
            <dt>本地兜底目录</dt>
            <dd>{{ config.wal_dir || '<日志目录>/wal' }}</dd>
          </div>
          <div class="log-process-strip__item">
            <dt>标准输出格式</dt>
            <dd>{{ config.stdout_format || '—' }}</dd>
          </div>
        </dl>
      </section>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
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

.log-grid-3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0 1rem;
}

.log-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.log-grid-3 :deep(.admin-field--select),
.log-grid-3 :deep(.admin-field--number),
.log-grid-2 :deep(.admin-field--number),
.log-grid-2 :deep(.admin-field--key),
.log-full :deep(.admin-field--long) {
  width: 100%;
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

.log-process-strip {
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-lg);
  background: var(--color-bg-subtle);
  padding: 0.75rem 1rem;
}

.log-process-strip__head {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  margin-bottom: 0.5rem;
}

.log-process-strip__title {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-weight: 600;
}

.log-process-strip__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.375rem 1.25rem;
  margin: 0;
}

.log-process-strip__item {
  display: flex;
  min-width: 0;
  align-items: baseline;
  gap: 0.5rem;
  font-size: 0.75rem;
  line-height: 1.5;
}

.log-process-strip__item dt {
  flex: none;
  color: var(--color-ink-muted);
}

.log-process-strip__item dd {
  margin: 0;
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-family: var(--font-mono);
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 640px) {
  .log-grid-3,
  .log-grid-2,
  .log-process-strip__grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
