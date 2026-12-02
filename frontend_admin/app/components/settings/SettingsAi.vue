<script setup lang="ts">
import { NAlert, NButton, NCard, NForm, NFormItem, NInput, NSwitch, NTag } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const MAX_QUICK_PROMPTS = 6
const quickPromptsText = ref('')
const avatarLoadFailed = ref(false)

// 归属切片 `ai.basics`：管理 AI 总闸与右下角助手浮窗外观（含全局快捷问句），
// 读-改-写不会覆盖 `ai.routing`（模型档位/场景路由）、`ai.quotas`（额度/并发）与 `scene_skills`。
const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('ai.basics', {
  loadErrorMessage: 'AI 基础配置加载失败',
  saveSuccessMessage: 'AI 基础与外观配置已保存',
  hydrate(raw) {
    return {
      ...raw,
      quick_prompts: Array.isArray(raw.quick_prompts) ? [...raw.quick_prompts] : [],
    }
  },
  onLoad(data) {
    quickPromptsText.value = (data.quick_prompts ?? []).join('\n')
    avatarLoadFailed.value = false
  },
  prepare(draft) {
    const prompts = parseQuickPrompts(quickPromptsText.value)
    return {
      ...draft,
      quick_prompts: prompts,
    }
  },
})

function parseQuickPrompts(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map(line => line.trim())
    .filter(Boolean)
}

const quickPromptCount = computed(() => parseQuickPrompts(quickPromptsText.value).length)

const avatarUrl = computed(() => (config.value?.avatar ?? '').trim())
const avatarInitial = computed(() => {
  const name = (config.value?.nickname ?? '').trim()
  return name ? name.slice(0, 1).toUpperCase() : 'AI'
})

watch(avatarUrl, () => {
  avatarLoadFailed.value = false
})
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-basics-card-title">
            <span>AI 能力与浮窗</span>
            <AdminInfoTip
              text="此处管理 AI 总闸与读者站右下角浮窗显示。模型配置池与场景路由请前往「模型与路由」，每日额度与并发策略请前往「额度与策略」。"
            />
          </span>
        </template>

        <SettingRow
          label="启用 AI 能力"
          tip="关闭后服务端不再调用任何模型：文章质量评分、AI 合规判定、摘要元信息、润色诊断与站内搜索问答全部不可用。右下角浮窗由下方独立开关控制，两者不联动。"
          data-label="启用 AI 能力（服务端可调用模型）"
        >
          <NSwitch v-model:value="config.enable" data-role="ai-enable-switch" />
        </SettingRow>

        <SettingRow
          label="显示右下角助手浮窗"
          tip="关闭仅隐藏读者站右下角浮窗入口；后端 AI 能力（质量评分、合规判定、元信息、润色等）不受影响。"
          :bordered="false"
        >
          <NSwitch v-model:value="config.assistant_enabled" data-role="ai-assistant-switch" />
        </SettingRow>

        <NAlert v-if="!config.enable" type="warning" :bordered="false" class="mt-3">
          AI 总闸已关闭。此时「文章审核设置」里的质量闸门与 AI 合规判定均失去判据：
          闸门保存会被拒绝，合规判定会走「AI 不可用落点」。
        </NAlert>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-basics-card-title">
            <span>助手外观与快捷问句</span>
            <AdminInfoTip text="配置读者站右下角 AI 助手展示的昵称、头像、简介及空对话快捷问句。" />
          </span>
        </template>

        <div class="ai-basics-grid">
          <NFormItem label="助手昵称">
            <NInput
              v-model:value="config.nickname"
              class="admin-field--key ai-basics-full"
              placeholder="例如：捏捏"
            />
          </NFormItem>

          <NFormItem label="助手头像 URL">
            <div class="ai-basics-avatar-row">
              <div class="ai-basics-avatar-preview" aria-hidden="true">
                <img
                  v-if="avatarUrl && !avatarLoadFailed"
                  :src="avatarUrl"
                  alt=""
                  data-role="ai-avatar-preview"
                  class="ai-basics-avatar-preview__img"
                  @error="avatarLoadFailed = true"
                >
                <span v-else class="ai-basics-avatar-preview__fallback">{{ avatarInitial }}</span>
              </div>
              <NInput
                v-model:value="config.avatar"
                class="admin-field--url ai-basics-full"
                placeholder="https://..."
              />
            </div>
          </NFormItem>
        </div>

        <NFormItem label="助手简介">
          <NInput
            v-model:value="config.abstract"
            class="admin-field--long ai-basics-full"
            type="textarea"
            :autosize="{ minRows: 2, maxRows: 4 }"
            placeholder="简短介绍助手能做什么"
          />
        </NFormItem>

        <NFormItem :show-feedback="false">
          <template #label>
            <span class="ai-basics-prompt-label">
              <span>全局空态快捷问句</span>
              <AdminInfoTip text="每行 1 条，最多 6 条，每条 ≤ 60 字；留空时读者站使用内置默认问句。" />
              <NTag
                size="small"
                :bordered="false"
                :type="quickPromptCount > MAX_QUICK_PROMPTS ? 'warning' : 'default'"
                data-role="ai-quick-prompts-count"
              >
                {{ quickPromptCount }} / {{ MAX_QUICK_PROMPTS }} 条
              </NTag>
            </span>
          </template>
          <NInput
            v-model:value="quickPromptsText"
            class="admin-field--long ai-basics-full"
            data-role="ai-quick-prompts"
            type="textarea"
            :autosize="{ minRows: 3, maxRows: 6 }"
            placeholder="例如：&#10;帮我找几篇讲 Go 并发的文章&#10;站内有哪些高赞的 Nuxt 笔记？"
          />
        </NFormItem>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存基础与外观配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.ai-basics-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.ai-basics-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0 1rem;
}

@media (min-width: 768px) {
  .ai-basics-grid {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr);
  }
}

.ai-basics-avatar-row {
  display: flex;
  width: 100%;
  min-width: 0;
  align-items: center;
  gap: 0.625rem;
}

.ai-basics-avatar-preview {
  display: inline-flex;
  width: 2.125rem;
  height: 2.125rem;
  flex: none;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-weight: 600;
}

.ai-basics-avatar-preview__img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.ai-basics-avatar-preview__fallback {
  line-height: 1;
}

.ai-basics-prompt-label {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
}

.ai-basics-full {
  width: 100%;
  max-width: none;
}
</style>
