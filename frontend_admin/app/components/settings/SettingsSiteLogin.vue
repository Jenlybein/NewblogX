<script setup lang="ts">
// 登录设置：用户名密码登录开关 + 登录失败限流（ADR-0029 改写版 / 票 481）。
//
// 这一页在字段按通道拆段之后只剩两件事：
//   - **密码登录**：它是"登录这件事"本身的开关（邮箱/手机号/QQ 三条通道各自的
//     开关跟着通道走了，见「用户操作」下的第三方登录与「验证码与通知」下的邮件/短信）；
//   - **登录失败限流**：它统计的是"登录尝试"，与走哪条通道无关，所以三种登录方式
//     共用同一套计数，留在这里是对的。
import { computed, ref } from 'vue'
import {
  NButton,
  NCard,
  NDivider,
  NForm,
  NFormItem,
  NInputNumber,
  NSwitch,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('site.login', {
  loadErrorMessage: '登录配置加载失败',
  saveSuccessMessage: '登录设置已保存',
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
      <NCard class="admin-card mb-4" title="登录方式与安全限流" size="small">
        <SettingRow
          label="用户名密码登录"
          tip="控制是否允许通过用户名与密码登录；邮箱、手机号、QQ 通道及图形验证码开关各自位于对应通道配置页。"
          :bordered="false"
        >
          <NSwitch v-model:value="config.login.username_pwd_login" />
        </SettingRow>

        <NDivider class="!my-3" />

        <div class="login-subhead">
          <span class="login-subhead__title">登录失败限流</span>
          <AdminInfoTip text="三种登录方式共用同一套失败计数：撞库不会只走单一入口。" />
        </div>

        <div class="login-rate-grid">
          <NFormItem label="统计窗口（分钟）">
            <NInputNumber
              v-model:value="config.login.login_fail_window_minute"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单账号窗口内最多失败">
            <NInputNumber
              v-model:value="config.login.login_fail_user_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
          <NFormItem label="单 IP 窗口内最多失败">
            <NInputNumber
              v-model:value="config.login.login_fail_ip_max"
              class="admin-field--number"
              :min="1"
            />
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存登录设置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.login-subhead {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin-bottom: 0.75rem;
}

.login-subhead__title {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.4;
}

.login-rate-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0 1rem;
}

.login-rate-grid :deep(.admin-field--number) {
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
  .login-rate-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
