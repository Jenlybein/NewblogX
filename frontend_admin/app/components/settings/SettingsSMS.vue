<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NCard, NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('sms', {
  loadErrorMessage: '短信配置加载失败',
  saveSuccessMessage: '短信配置已保存',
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
          <div class="card-head">
            <span class="card-head__title">阿里云短信认证</span>
            <AdminInfoTip
              text="走阿里云「号码认证服务 → 短信认证」，免申请签名与模板，验证码由阿里云生成并核验。手机号登录兼首次登录即注册；凭据未填完整时开启开关会导致发码报错。"
            />
          </div>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">手机号登录</span>
            <NSwitch
              v-model:value="config.phone_login"
              aria-label="启用手机号登录"
              data-role="sms-phone-login"
            />
          </div>
        </template>

        <div class="sms-grid">
          <NFormItem label="AccessKey ID">
            <NInput
              v-model:value="config.access_key_id"
              class="admin-field--key"
              placeholder="阿里云 RAM 用户的 AccessKey ID"
            />
          </NFormItem>
          <NFormItem label="AccessKey Secret">
            <NInput
              v-model:value="config.access_key_secret"
              class="admin-field--secret"
              type="password"
              show-password-on="click"
              placeholder="留 ****** 表示不修改"
            />
          </NFormItem>
          <NFormItem label="接入点">
            <NInput
              v-model:value="config.endpoint"
              class="admin-field--url"
              placeholder="留空使用 dypnsapi.aliyuncs.com"
            />
          </NFormItem>
          <NFormItem label="短信签名">
            <NInput
              v-model:value="config.sign_name"
              class="admin-field--key"
              placeholder="控制台赠送的签名，需与赠送模板配套"
            />
          </NFormItem>
          <NFormItem label="短信模板 Code">
            <NInput
              v-model:value="config.template_code"
              class="admin-field--key"
              placeholder="控制台赠送的短信认证模板 Code"
            />
          </NFormItem>
          <NFormItem label="调用超时（秒）">
            <NInputNumber
              v-model:value="config.timeout_sec"
              class="admin-field--number"
              :min="1"
              :max="60"
              placeholder="默认 10"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">发码限流</span>
            <AdminInfoTip text="短信成本远高于邮件，与邮件通道分开计数、互不占用额度。" />
          </div>
        </template>

        <div class="sms-grid">
          <NFormItem label="短信验证码有效期（分钟）">
            <NInputNumber
              v-model:value="config.sms_code_timeout"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="短信限流窗口（秒）">
            <NInputNumber
              v-model:value="config.sms_send_window_second"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单手机号窗口内最多发码">
            <NInputNumber
              v-model:value="config.sms_send_per_phone_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单 IP 窗口内最多发码">
            <NInputNumber
              v-model:value="config.sms_send_per_ip_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存短信配置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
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

.sms-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.sms-grid :deep(.admin-field--key),
.sms-grid :deep(.admin-field--secret),
.sms-grid :deep(.admin-field--url),
.sms-grid :deep(.admin-field--number) {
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
  .sms-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
