<script setup lang="ts">
// 站点基础：备案号与 SEO（票 535 起 AI 总闸收口回「AI 助手 → 基础与外观」）。
//
// 与其它站点子页共用 `site` 段端点，归属登记在 `RUNTIME_CONFIG_SLICES`（`site.basics`），
// 保存走统一的读-改-写会话 `useRuntimeSectionEditor`。
import { NAlert, NButton, NCard, NForm, NFormItem, NInput } from 'naive-ui'

import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('site.basics', {
  loadErrorMessage: '站点基础配置加载失败',
  saveSuccessMessage: '站点基础配置已保存',
  saveErrorFallback: '保存失败',
})
</script>

<template>
  <div class="admin-settings-panel">
    <NAlert type="info" :bordered="false" class="mb-4">
      这一页管理「备案号」与「SEO」两组字段；保存时不会影响其它站点配置块
      （登录策略、发布治理、私信及主题装饰）。AI 总闸已归入「站点配置 → AI 助手 → 基础与外观」。
    </NAlert>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="基础信息" size="small">
        <NFormItem label="备案号">
          <NInput v-model:value="config.site_info.beian" class="admin-field--key" />
        </NFormItem>
      </NCard>

      <NCard class="admin-card mb-4" title="SEO" size="small">
        <NFormItem label="SEO 关键词">
          <NInput v-model:value="config.seo.keywords" class="admin-field--long" placeholder="多个关键词用英文逗号分隔" />
        </NFormItem>
        <NFormItem label="SEO 描述">
          <NInput
            v-model:value="config.seo.description"
            class="admin-field--long"
            type="textarea"
            :autosize="{ minRows: 3, maxRows: 5 }" />
        </NFormItem>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存站点基础配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>
