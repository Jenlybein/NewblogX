<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NCard, NForm, NFormItem, NInput, NSwitch, NTag } from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('oauth', {
  loadErrorMessage: '第三方登录配置加载失败',
  saveSuccessMessage: '第三方登录配置已保存',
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
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="card-head-title">QQ 登录</span>
        </template>
        <template #header-extra>
          <div class="oauth-header-extra">
            <NTag size="small" type="warning" :bordered="false">前台未接入</NTag>
            <AdminInfoTip
              text="读者站目前没有 QQ 登录入口与回调链路，填好凭据暂不生效；凭据为空时打开开关会在入口上线后报错。"
            />
            <NSwitch
              v-model:value="config.qq_login"
              aria-label="启用 QQ 登录"
              data-role="oauth-qq-login"
            />
          </div>
        </template>

        <div class="oauth-grid">
          <NFormItem label="AppID">
            <NInput
              v-model:value="config.app_id"
              class="admin-field--key"
              placeholder="QQ 互联应用管理里的 APP ID"
            />
          </NFormItem>
          <NFormItem label="AppKey">
            <NInput
              v-model:value="config.app_key"
              class="admin-field--secret"
              type="password"
              show-password-on="click"
              placeholder="留 ****** 表示不修改"
            />
          </NFormItem>
        </div>

        <NFormItem label="回调地址" class="oauth-full">
          <NInput
            v-model:value="config.redirect"
            class="admin-field--url"
            placeholder="https://yourdomain.com/oauth/qq/callback"
          />
        </NFormItem>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存第三方登录配置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.card-head-title {
  color: var(--color-ink);
  font-weight: 600;
}

.oauth-header-extra {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.oauth-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.oauth-grid :deep(.admin-field--key),
.oauth-grid :deep(.admin-field--secret),
.oauth-full :deep(.admin-field--url) {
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
  .oauth-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
