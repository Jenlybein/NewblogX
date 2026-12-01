<script setup lang="ts">
import { NAlert, NButton, NCard, NForm, NFormItem, NInput, NSwitch } from 'naive-ui'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

// 归属切片 `ai.basics`：管理 AI 总闸与右下角助手浮窗外观，
// 读-改-写不会覆盖 `ai.routing`（模型档位/场景路由）、`ai.quotas`（额度/并发）与 `scene_skills`。
const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('ai.basics', {
  loadErrorMessage: 'AI 基础配置加载失败',
  saveSuccessMessage: 'AI 基础与外观配置已保存',
})
</script>

<template>
  <div class="admin-settings-panel">
    <NAlert type="info" :bordered="false" class="mb-4">
      这里集中管理<strong>AI 总闸</strong>与<strong>读者站右下角 AI 助手浮窗</strong>外观。
      模型配置池、模型档位与场景路由在「模型与路由」子页；每日额度与并发策略在「额度与策略」子页。
    </NAlert>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="AI 总闸" size="small">
        <NFormItem label="启用 AI 能力（服务端可调用模型）">
          <NSwitch v-model:value="config.enable" />
        </NFormItem>
        <NAlert type="info" :bordered="false" class="mb-3">
          关掉之后服务端<strong>不再调用任何模型</strong>：文章质量评分、AI 合规判定、
          摘要元信息、润色诊断与站内搜索问答全部不可用。右下角浮窗由下方独立开关控制，两者不联动。
        </NAlert>
        <NAlert v-if="!config.enable" type="warning" :bordered="false">
          AI 总闸已关闭。此时「文章审核设置」里的质量闸门与 AI 合规判定均失去判据：
          闸门保存会被拒绝，合规判定会走「AI 不可用落点」。
        </NAlert>
      </NCard>

      <NCard class="admin-card mb-4" title="右下角助手浮窗与外观" size="small">
        <NFormItem label="显示右下角 AI 助手浮窗">
          <NSwitch v-model:value="config.assistant_enabled" />
        </NFormItem>
        <NAlert type="info" :bordered="false" class="mb-4">
          关掉只是让读者站浮窗不出现：后端 AI 能力（评分 / 合规判定 / 元信息 / 润色）完全不受影响。
        </NAlert>
        <NFormItem label="助手昵称">
          <NInput v-model:value="config.nickname" class="admin-field--key" />
        </NFormItem>
        <NFormItem label="助手头像 URL">
          <NInput v-model:value="config.avatar" class="admin-field--url" />
        </NFormItem>
        <NFormItem label="助手简介">
          <NInput
            v-model:value="config.abstract"
            class="admin-field--long"
            type="textarea"
            :autosize="{ minRows: 2, maxRows: 4 }"
          />
        </NFormItem>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存基础与外观配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>
