<script setup lang="ts">
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NModal,
  NPopconfirm,
  NSelect,
  NTag,
  useMessage,
} from 'naive-ui'
import type { SelectOption } from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
// 必须显式 import：components/ 下的子目录会带路径前缀注册成 `SettingsAiProviderList`，
// 模板里写 `<AiProviderList />` 解析不到。
import AiProviderList from '~/components/settings/AiProviderList.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type { AIProviderItem, AIRuntimeConfig } from '~/types/api'

type AIProfile = AIRuntimeConfig['profiles'][string]

const DEFAULT_PROFILE_KEY = 'default'
const PROFILE_KEY_PATTERN = /^[a-z0-9][a-z0-9_-]{0,31}$/

const EFFORT_OPTIONS: SelectOption[] = [
  { label: '默认（不覆盖）', value: '' },
  { label: '关闭（off）', value: 'off' },
  { label: '低（low）', value: 'low' },
  { label: '中（medium）', value: 'medium' },
  { label: '高（high）', value: 'high' },
]

const SCENE_ITEMS = [
  { key: 'scoring', label: '文章质量评分', desc: '投稿质量闸门与作者主动重评' },
  { key: 'moderation', label: '合规判定', desc: '异步文章合规机审' },
  { key: 'metainfo', label: '元信息生成', desc: '标题、摘要、分类与标签建议' },
  { key: 'overwrite', label: '选区润色改写', desc: '写作页划词流式改写' },
  { key: 'diagnose', label: '选区内容诊断', desc: '写作页划词语法与表达诊断' },
  { key: 'search_rewrite', label: '搜索改写', desc: '站内检索意图识别与关键词改写' },
  { key: 'search_answer', label: '搜索作答', desc: '基于站内检索结果的流式回答' },
  { key: 'agent_chat', label: '智能体对话', desc: '全站右下角捏捏的导览与客服对话' },
  { key: 'article_companion', label: '阅读页伴读', desc: '文章阅读页上下文伴读与划词解惑' },
  { key: 'agent_router', label: '智能体意图分流', desc: '将自由提问轻量分类为伴读/导览/客服/直答（未显式指定时默认优先走 fast 档位）' },
] as const

const message = useMessage()
const providers = ref<AIProviderItem[]>([])
const providerListRef = ref<{ openCreate: () => void } | null>(null)

const showAddProfileModal = ref(false)
const newProfileKey = ref('')
const newProfileLabel = ref('')
const newProfileProviderId = ref('')
const newProfileTemp = ref(0.7)
const newProfileEffort = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('ai.routing', {
  loadErrorMessage: '模型与路由配置加载失败',
  saveSuccessMessage: '模型与路由配置已保存',
  hydrate(raw) {
    const profiles: Record<string, AIProfile> = { ...(raw.profiles ?? {}) }
    if (!profiles[DEFAULT_PROFILE_KEY]) {
      profiles[DEFAULT_PROFILE_KEY] = {
        label: '默认主力',
        provider_id: '',
        fallback_provider_id: '',
        temperature: raw.temperature > 0 && raw.temperature <= 2 ? raw.temperature : 0.7,
        effort: '',
      }
    }
    return {
      ...raw,
      profiles,
      scene_routes: { ...(raw.scene_routes ?? {}) },
    }
  },
})

function handleProvidersChanged(list: AIProviderItem[]) {
  providers.value = list
}

function openCreateProvider() {
  providerListRef.value?.openCreate()
}

function openAddProfileModal() {
  newProfileKey.value = ''
  newProfileLabel.value = ''
  newProfileProviderId.value = ''
  newProfileTemp.value = 0.7
  newProfileEffort.value = ''
  showAddProfileModal.value = true
}

const providerOptions = computed<SelectOption[]>(() =>
  providers.value.map(item => ({
    label: `${item.name}（${item.vendor} / ${item.model}）`,
    value: item.id,
  })),
)

function fallbackProviderOptions(primaryId: string): SelectOption[] {
  return providerOptions.value.map(opt => ({
    ...opt,
    disabled: Boolean(primaryId) && opt.value === primaryId,
  }))
}

const orderedProfileKeys = computed<string[]>(() => {
  const keys = Object.keys(config.value?.profiles ?? {})
  const custom = keys.filter(k => k !== DEFAULT_PROFILE_KEY).sort()
  return keys.includes(DEFAULT_PROFILE_KEY) ? [DEFAULT_PROFILE_KEY, ...custom] : custom
})

const orderedProfiles = computed<Array<{ key: string; profile: AIProfile }>>(() => {
  const profiles = config.value?.profiles ?? {}
  const list: Array<{ key: string; profile: AIProfile }> = []
  for (const key of orderedProfileKeys.value) {
    const profile = profiles[key]
    if (profile) {
      list.push({ key, profile })
    }
  }
  return list
})

const routeProfileOptions = computed<SelectOption[]>(() => {
  const profiles = config.value?.profiles ?? {}
  return [
    { label: '跟随 default（默认主力）', value: '' },
    ...orderedProfileKeys.value
      .filter(key => key !== DEFAULT_PROFILE_KEY)
      .map(key => ({
        label: `${key}（${profiles[key]?.label || key}）`,
        value: key,
      })),
  ]
})

function addProfile() {
  if (!config.value) return
  const key = newProfileKey.value.trim().toLowerCase()
  if (!PROFILE_KEY_PATTERN.test(key)) {
    message.warning('档位标识只能包含小写字母、数字、下划线或连字符，长度 1–32')
    return
  }
  if (config.value.profiles[key]) {
    message.warning(`档位「${key}」已存在`)
    return
  }
  if (!newProfileProviderId.value) {
    message.warning('请先为自定义档位选择一个主模型实例')
    return
  }

  config.value.profiles = {
    ...config.value.profiles,
    [key]: {
      label: newProfileLabel.value.trim() || key,
      provider_id: newProfileProviderId.value,
      fallback_provider_id: '',
      temperature: newProfileTemp.value,
      effort: newProfileEffort.value,
    },
  }

  showAddProfileModal.value = false
  newProfileKey.value = ''
  newProfileLabel.value = ''
  newProfileProviderId.value = ''
  newProfileTemp.value = 0.7
  newProfileEffort.value = ''
}

function affectedScenesForProfile(key: string): string[] {
  const routes = config.value?.scene_routes ?? {}
  const knownMap = new Map<string, string>(SCENE_ITEMS.map(item => [item.key, `${item.label}（${item.key}）`]))
  const affected: string[] = []
  for (const item of SCENE_ITEMS) {
    if (routes[item.key] === key) {
      affected.push(`${item.label}（${item.key}）`)
    }
  }
  for (const [sceneKey, target] of Object.entries(routes)) {
    if (target === key && !knownMap.has(sceneKey)) {
      affected.push(sceneKey)
    }
  }
  return affected
}

function removeProfileConfirmText(key: string): string {
  const affected = affectedScenesForProfile(key)
  if (affected.length === 0) {
    return `当前无场景绑定到「${key}」，确定删除该档位？`
  }
  return `删除后，以下场景将自动回落到 default：${affected.join('、')}。确定删除？`
}

function removeProfile(key: string) {
  if (!config.value || key === DEFAULT_PROFILE_KEY) return
  config.value.profiles = Object.fromEntries(
    Object.entries(config.value.profiles).filter(([k]) => k !== key),
  )

  // 删除自定义档位时，把指向该档位的场景路由安全回落至 default。
  config.value.scene_routes = Object.fromEntries(
    Object.entries(config.value.scene_routes).filter(([, target]) => target !== key),
  )
}

function updatePrimaryProvider(key: string, value: string | null) {
  const profile = config.value?.profiles?.[key]
  if (!profile) return
  profile.provider_id = value ?? ''
  if (profile.provider_id && profile.fallback_provider_id === profile.provider_id) {
    profile.fallback_provider_id = ''
  }
}

function updateFallbackProvider(key: string, value: string | null) {
  const profile = config.value?.profiles?.[key]
  if (!profile) return
  profile.fallback_provider_id = value ?? ''
}

function updateSceneRoute(scene: string, value: string | null) {
  if (!config.value) return
  const target = (value ?? '').trim()
  const filtered = Object.fromEntries(
    Object.entries(config.value.scene_routes).filter(([k]) => k !== scene),
  )
  if (!target || target === DEFAULT_PROFILE_KEY) {
    config.value.scene_routes = filtered
  } else {
    config.value.scene_routes = { ...filtered, [scene]: target }
  }
}
</script>

<template>
  <div class="admin-settings-panel admin-settings-panel--wide">
    <NCard class="admin-card mb-4" size="small">
      <template #header>
        <span class="ai-models-card-title">
          <span>1. 模型配置池（Provider）</span>
          <AdminInfoTip
            text="可同时维护多家供应商的模型实例，供下方「模型档位」绑定为主模型或备用模型；「设为兜底」仅在 default 档位留空时生效。"
            :max-width="320"
          />
        </span>
      </template>
      <template #header-extra>
        <NButton size="small" type="primary" ghost data-role="open-create-provider" @click="openCreateProvider">
          + 添加模型实例
        </NButton>
      </template>

      <AiProviderList ref="providerListRef" @changed="handleProvidersChanged" />
    </NCard>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-models-card-title">
            <span>2. 模型档位（Profile）</span>
            <AdminInfoTip
              text="三层路由：模型配置池（Provider）→ 模型档位（Profile）→ 场景路由（Scene Route）。换底层模型只需改档位绑定 1 处；主模型遇到非 4xx 故障耗尽重试（或流式首帧前失败）时，会自动降级至该档位的备用模型。"
              :max-width="340"
            />
          </span>
        </template>
        <template #header-extra>
          <NButton
            size="small"
            type="primary"
            ghost
            data-role="open-add-profile-modal"
            @click="openAddProfileModal"
          >
            + 新增档位
          </NButton>
        </template>

        <div class="ai-profile-list">
          <div
            v-for="{ key, profile } in orderedProfiles"
            :key="key"
            class="ai-profile-card"
            :data-profile-key="key"
          >
            <div class="ai-profile-card__head">
              <div class="flex items-center gap-2">
                <span class="font-mono font-medium">{{ key }}</span>
                <NTag
                  v-if="key === DEFAULT_PROFILE_KEY"
                  type="info"
                  size="small"
                  :bordered="false"
                >
                  内置 · 不可删除
                </NTag>
              </div>
              <NPopconfirm
                v-if="key !== DEFAULT_PROFILE_KEY"
                @positive-click="removeProfile(key)"
              >
                <template #trigger>
                  <NButton size="tiny" type="error" ghost>删除档位</NButton>
                </template>
                <span :data-profile-delete-hint="key">{{ removeProfileConfirmText(key) }}</span>
              </NPopconfirm>
            </div>

            <div class="ai-profile-grid">
              <NFormItem label="显示名称" class="ai-profile-col-label" :show-feedback="false">
                <NInput
                  v-model:value="profile.label"
                  class="admin-field--key ai-control-full"
                  placeholder="如 默认主力 / 轻量高速"
                />
              </NFormItem>
              <NFormItem label="主模型实例" class="ai-profile-col-primary" :show-feedback="false">
                <NSelect
                  :value="profile.provider_id || null"
                  :options="providerOptions"
                  :clearable="key === DEFAULT_PROFILE_KEY"
                  class="admin-field--select ai-control-full"
                  :placeholder="key === DEFAULT_PROFILE_KEY ? '留空兼容已启用的兜底配置' : '必选主模型实例'"
                  @update:value="(val: string | null) => updatePrimaryProvider(key, val)"
                />
              </NFormItem>
              <NFormItem label="备用模型实例（可选）" class="ai-profile-col-fallback" :show-feedback="false">
                <NSelect
                  :value="profile.fallback_provider_id || null"
                  :options="fallbackProviderOptions(profile.provider_id)"
                  clearable
                  class="admin-field--select ai-control-full"
                  placeholder="不启用自动降级"
                  @update:value="(val: string | null) => updateFallbackProvider(key, val)"
                />
              </NFormItem>
              <NFormItem label="采样温度" class="ai-profile-col-temp" :show-feedback="false">
                <NInputNumber
                  v-model:value="profile.temperature"
                  class="admin-field--number ai-control-full"
                  :min="0"
                  :max="2"
                  :step="0.1"
                />
              </NFormItem>
              <NFormItem label="思考深度（Effort）" class="ai-profile-col-effort" :show-feedback="false">
                <NSelect
                  v-model:value="profile.effort"
                  :options="EFFORT_OPTIONS"
                  class="admin-field--select ai-control-full"
                />
              </NFormItem>
            </div>
          </div>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-models-card-title">
            <span>3. 场景路由绑定（Scene Route）</span>
            <AdminInfoTip
              text="未单独指定的场景会自动回落到 default 档位。轻量任务（如改写、诊断、搜索改写、意图分流）建议绑定到 fast 等轻量档位以降低成本和延迟。"
              :max-width="320"
            />
          </span>
        </template>

        <div class="ai-scene-grid">
          <div
            v-for="item in SCENE_ITEMS"
            :key="item.key"
            class="ai-scene-row"
          >
            <div class="ai-scene-meta">
              <span class="ai-scene-label">{{ item.label }}</span>
              <span class="ai-scene-key">{{ item.key }}</span>
              <AdminInfoTip :text="item.desc" />
            </div>
            <NSelect
              :value="config.scene_routes[item.key] || ''"
              :options="routeProfileOptions"
              size="small"
              class="admin-field--select ai-scene-select"
              :data-scene-route="item.key"
              @update:value="(val: string | null) => updateSceneRoute(item.key, val)"
            />
          </div>
        </div>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存模型与路由配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>

    <NModal
      v-model:show="showAddProfileModal"
      preset="card"
      title="新增自定义档位"
      class="ai-add-profile-modal"
      :bordered="false"
    >
      <NForm label-placement="top">
        <div class="ai-modal-grid">
          <NFormItem label="档位标识" required>
            <NInput
              v-model:value="newProfileKey"
              class="admin-field--key ai-control-full"
              data-role="new-profile-key"
              placeholder="如 fast / strong"
            />
          </NFormItem>
          <NFormItem label="显示名称">
            <NInput
              v-model:value="newProfileLabel"
              class="admin-field--key ai-control-full"
              data-role="new-profile-label"
              placeholder="如 轻量高速"
            />
          </NFormItem>
        </div>

        <NFormItem label="主模型实例" required>
          <NSelect
            :value="newProfileProviderId || null"
            :options="providerOptions"
            class="admin-field--select ai-control-full"
            data-role="new-profile-provider"
            placeholder="选择主模型实例"
            @update:value="(val: string | null) => { newProfileProviderId = val ?? '' }"
          />
        </NFormItem>

        <div class="ai-modal-grid">
          <NFormItem label="采样温度">
            <NInputNumber
              v-model:value="newProfileTemp"
              class="admin-field--number ai-control-full"
              :min="0"
              :max="2"
              :step="0.1"
            />
          </NFormItem>
          <NFormItem label="思考深度">
            <NSelect
              v-model:value="newProfileEffort"
              :options="EFFORT_OPTIONS"
              class="admin-field--select ai-control-full"
            />
          </NFormItem>
        </div>
      </NForm>
      <template #footer>
        <div class="flex justify-end gap-2">
          <NButton @click="showAddProfileModal = false">取消</NButton>
          <NButton type="primary" data-role="confirm-add-profile" @click="addProfile">确认新增</NButton>
        </div>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.ai-models-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.ai-profile-list {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.ai-profile-card {
  padding: 0.875rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
}

.ai-profile-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.ai-profile-grid {
  display: grid;
  grid-template-columns: repeat(12, minmax(0, 1fr));
  gap: 0.75rem;
}

.ai-profile-col-label,
.ai-profile-col-primary,
.ai-profile-col-fallback {
  grid-column: span 12 / span 12;
}

.ai-profile-col-temp,
.ai-profile-col-effort {
  grid-column: span 6 / span 6;
}

@media (min-width: 768px) {
  .ai-profile-col-label {
    grid-column: span 3 / span 3;
  }

  .ai-profile-col-primary {
    grid-column: span 5 / span 5;
  }

  .ai-profile-col-fallback {
    grid-column: span 4 / span 4;
  }

  .ai-profile-col-temp {
    grid-column: span 3 / span 3;
  }

  .ai-profile-col-effort {
    grid-column: span 4 / span 4;
  }
}

.ai-control-full {
  width: 100%;
  min-width: 0;
  max-width: none;
}

.ai-scene-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.5rem 1.5rem;
}

@media (min-width: 1200px) {
  .ai-scene-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ai-scene-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 210px;
  align-items: center;
  gap: 0.75rem;
  padding: 0.5rem 0;
  border-bottom: 1px solid var(--color-line-faint);
}

@media (max-width: 520px) {
  .ai-scene-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 0.375rem;
  }
}

.ai-scene-meta {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 0.375rem;
}

.ai-scene-label {
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ai-scene-key {
  flex: none;
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  white-space: nowrap;
}

.ai-scene-select {
  width: 100%;
  min-width: 0;
  max-width: 210px;
}

.ai-modal-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 0.75rem;
}

@media (max-width: 520px) {
  .ai-modal-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>

<style>
.n-modal.ai-add-profile-modal {
  width: 520px;
  max-width: calc(100vw - 32px);
}
</style>
