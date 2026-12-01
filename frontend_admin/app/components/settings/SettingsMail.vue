<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NCard, NForm, NFormItem, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('mail', {
  loadErrorMessage: '邮件配置加载失败',
  saveSuccessMessage: '邮件配置已保存，下一次发信即生效',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)

// 官方只支持这两个地域。做下拉而不是自由输入：
// 填错地域只会拿到一句莫名其妙的 API 错误，而这是能提前避免的。
const regionOptions = [
  { label: '广州（ap-guangzhou）', value: 'ap-guangzhou' },
  { label: '中国香港（ap-hongkong）', value: 'ap-hongkong' },
]
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">邮箱入口</span>
            <AdminInfoTip
              text="控制读者站是否展示邮箱登录与注册入口；若 SES 密钥未填写完整便开启开关，用户点击获取验证码将直接报错。"
            />
          </div>
        </template>

        <div class="mail-switch-grid">
          <div class="mail-switch-tile">
            <span class="mail-switch-tile__label">邮箱验证码登录</span>
            <NSwitch
              v-model:value="config.email_login"
              aria-label="邮箱验证码登录"
              data-role="mail-email-login"
            />
          </div>
          <div class="mail-switch-tile">
            <div class="mail-switch-tile__meta">
              <span class="mail-switch-tile__label">邮箱注册</span>
              <AdminInfoTip
                text="默认关闭（站点默认注册只走手机号）。与邮箱登录分开控制，避免连带关闭已注册用户的绑定邮箱发码。"
              />
            </div>
            <NSwitch
              v-model:value="config.email_register"
              aria-label="邮箱注册"
              data-role="mail-email-register"
            />
          </div>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">腾讯云 SES 凭据</span>
            <AdminInfoTip
              text="腾讯云 SES 仅支持模板发信，正文由控制台审核过的模板渲染。模板变量为 action / code / timeout，注册、重置密码、绑定邮箱与邮箱登录四个场景共用同一模板。"
            />
          </div>
        </template>

        <div class="mail-grid">
          <NFormItem label="SecretId">
            <NInput
              v-model:value="config.secret_id"
              class="admin-field--secret"
              placeholder="腾讯云 API 密钥 ID"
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
          <NFormItem label="地域">
            <NSelect
              v-model:value="config.region"
              class="admin-field--select"
              :options="regionOptions"
            />
          </NFormItem>
          <NFormItem>
            <template #label>
              <span class="field-label-inline">
                <span>Endpoint</span>
                <AdminInfoTip text="仅国际站需要修改，留空默认使用 ses.tencentcloudapi.com。" />
              </span>
            </template>
            <NInput
              v-model:value="config.endpoint"
              class="admin-field--url"
              placeholder="留空用默认 ses.tencentcloudapi.com"
            />
          </NFormItem>
          <NFormItem label="发信地址">
            <NInput
              v-model:value="config.from_address"
              class="admin-field--url"
              placeholder="noreply@yourdomain.com（须已在控制台验证）"
            />
          </NFormItem>
          <NFormItem label="发件人显示名">
            <NInput
              v-model:value="config.from_name"
              class="admin-field--key"
              placeholder="技术博客"
            />
          </NFormItem>
          <NFormItem label="验证码模板 ID">
            <NInputNumber
              v-model:value="config.template_id"
              class="admin-field--number"
              :min="0"
              placeholder="控制台里的数字 ID"
            />
          </NFormItem>
          <NFormItem label="单次调用超时（秒）">
            <NInputNumber
              v-model:value="config.timeout_sec"
              class="admin-field--number"
              :min="1"
              :max="60"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">发码限流</span>
            <AdminInfoTip text="邮件与短信分开计数：短信成本远高于邮件，两条通道配额互不占用。" />
          </div>
        </template>

        <div class="mail-grid">
          <NFormItem label="验证码有效期（分钟）">
            <NInputNumber
              v-model:value="config.email_code_timeout"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="发码限流窗口（秒）">
            <NInputNumber
              v-model:value="config.email_send_window_second"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单邮箱窗口内最多发码">
            <NInputNumber
              v-model:value="config.email_send_per_email_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单 IP 窗口内最多发码">
            <NInputNumber
              v-model:value="config.email_send_per_ip_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存邮件配置</NButton>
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

.mail-switch-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.625rem 1.25rem;
}

.mail-switch-tile {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
  padding: 0.625rem 0.875rem;
}

.mail-switch-tile__meta {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.mail-switch-tile__label {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
}

.mail-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.mail-grid :deep(.admin-field--secret),
.mail-grid :deep(.admin-field--select),
.mail-grid :deep(.admin-field--url),
.mail-grid :deep(.admin-field--key),
.mail-grid :deep(.admin-field--number) {
  width: 100%;
  max-width: 100%;
}

.field-label-inline {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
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
  .mail-switch-grid,
  .mail-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
