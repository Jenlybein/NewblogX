<script setup lang="ts">
// 站点基础：备案号与 SEO（票 535 起 AI 总闸收口回「AI 助手 → 基础与外观」）。
//
// 与其它站点子页共用 `site` 段端点，归属登记在 `RUNTIME_CONFIG_SLICES`（`site.basics`），
// 保存走统一的读-改-写会话 `useRuntimeSectionEditor`。
import { computed, ref } from 'vue'
import { NButton, NCard, NForm, NFormItem, NInput } from 'naive-ui'

import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('site.basics', {
  loadErrorMessage: '站点基础配置加载失败',
  saveSuccessMessage: '站点基础配置已保存',
  saveErrorFallback: '保存失败',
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
      <NCard class="admin-card mb-4" title="基础信息与 SEO" size="small">
        <div class="basics-grid">
          <NFormItem label="备案号">
            <NInput
              v-model:value="config.site_info.beian"
              class="admin-field--key"
              placeholder="例如：京ICP备XXXXXXXX号"
            />
          </NFormItem>
          <NFormItem label="SEO 关键词">
            <NInput
              v-model:value="config.seo.keywords"
              class="admin-field--long"
              placeholder="多个关键词用英文逗号分隔"
            />
          </NFormItem>
        </div>

        <NFormItem label="SEO 描述" class="basics-full">
          <NInput
            v-model:value="config.seo.description"
            class="admin-field--long"
            type="textarea"
            :autosize="{ minRows: 3, maxRows: 5 }"
            placeholder="站点简介，展示在搜索引擎结果摘要中"
          />
        </NFormItem>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" @click="save">保存站点基础配置</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.basics-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.basics-grid :deep(.admin-field--key),
.basics-grid :deep(.admin-field--long),
.basics-full :deep(.admin-field--long) {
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
  .basics-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
