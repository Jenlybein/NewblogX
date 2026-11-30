<script setup lang="ts">
import { NAlert, NButton, NCard, NForm, NFormItem, NInput, NSwitch } from 'naive-ui'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('oauth', {
  loadErrorMessage: '第三方登录配置加载失败',
  saveSuccessMessage: '第三方登录配置已保存',
})
</script>

<template>
  <div class="admin-settings-panel">
    <NAlert type="warning" :bordered="false" class="mb-4">
      读者站目前<strong>没有 QQ 登录入口</strong>，这里配好了也不会生效（回调链路还没补）。
      先填着无妨，等入口上线即可用。
    </NAlert>
    <NAlert type="info" :bordered="false" class="mb-4">
      「QQ 登录」开关已搬回本页（票 481）：通道开关跟着通道走，配完密钥顺手就能开，
      不必再跑到「站点配置 → 登录设置」。配置为空时打开开关，用户点登录会直接报错。
    </NAlert>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="QQ 登录" size="small">
        <NFormItem label="启用 QQ 登录">
          <NSwitch v-model:value="config.qq_login" data-role="oauth-qq-login" />
        </NFormItem>
      </NCard>

      <NFormItem label="AppID">
        <NInput v-model:value="config.app_id" class="admin-field--key" placeholder="QQ 互联应用管理里的 APP ID" />
      </NFormItem>
      <NFormItem label="AppKey">
        <NInput
          v-model:value="config.app_key" class="admin-field--secret"
          type="password"
          show-password-on="click"
          placeholder="留 ****** 表示不修改"
        />
      </NFormItem>
      <NFormItem label="回调地址">
        <NInput v-model:value="config.redirect" class="admin-field--url" placeholder="https://yourdomain.com/oauth/qq/callback" />
      </NFormItem>
      <NButton type="primary" :loading="saving" @click="save">保存第三方登录配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

