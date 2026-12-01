<script setup lang="ts">
// 私信：站点级陌生人策略与按对限流（ADR-0018 / ADR-0029 拆页后的第四页）。
import { computed, ref } from 'vue'
import { NButton, NCard, NDivider, NForm, NFormItem, NInputNumber, NSwitch } from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('site.chat', {
  loadErrorMessage: '私信配置加载失败',
  saveSuccessMessage: '私信配置已保存',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="私信策略与限流" size="small">
        <SettingRow
          label="允许陌生人发私信"
          tip="站点级策略，对所有人统一生效。关闭后，未关注且非粉丝的用户无法发送私信，已关注的熟人不受影响。"
          :bordered="false"
        >
          <NSwitch v-model:value="config.chat.stranger_msg_enabled" />
        </SettingRow>

        <NDivider class="!my-3" />

        <div class="chat-subhead">
          <span class="chat-subhead__title">发送限流</span>
          <AdminInfoTip text="按「发件人 → 收件人」维度分别计数；两项参数保存后立即生效，无需重启服务。" />
        </div>

        <div class="chat-rate-grid">
          <NFormItem label="发送间隔">
            <NInputNumber
              v-model:value="config.chat.rate_window_sec"
              :min="1"
              :max="86400"
              :step="1"
              class="admin-field--number"
              data-role="site-chat-rate-window"
            >
              <template #suffix>秒/条</template>
            </NInputNumber>
          </NFormItem>
          <NFormItem label="每日上限">
            <NInputNumber
              v-model:value="config.chat.rate_daily_max"
              :min="1"
              :max="9999"
              :step="1"
              class="admin-field--number"
              data-role="site-chat-rate-daily"
            >
              <template #suffix>条/日</template>
            </NInputNumber>
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存私信配置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.chat-subhead {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin-bottom: 0.75rem;
}

.chat-subhead__title {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.4;
}

.chat-rate-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.chat-rate-grid :deep(.admin-field--number) {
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

@media (max-width: 640px) {
  .chat-rate-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
