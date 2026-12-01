<script setup lang="ts">
import {
  NAlert,
  NButton,
  NCard,
  NDivider,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NPopconfirm,
  NSelect,
  NSpace,
  NTag,
  useMessage,
} from 'naive-ui'
import type { SelectOption } from 'naive-ui'

import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type { AIProviderItem, AIRuntimeConfig } from '~/types/api'
// 必须显式 import：components/ 下的子目录会带路径前缀注册成 `SettingsAiProviderList`，
// 模板里写 `<AiProviderList />` 解析不到。
import AiProviderList from '~/components/settings/AiProviderList.vue'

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
  <div class="admin-settings-panel">
    <NAlert type="info" :bordered="false" class="mb-4">
      三层模型路由：<strong>模型配置池（Provider）→ 模型档位（Profile）→ 场景路由（Scene Route）</strong>。
      换底层模型只需修改档位绑定 1 处；主模型遇到非 4xx 故障耗尽重试（或流式首帧前失败）时，会自动降级至该档位的备用模型。
    </NAlert>

    <NCard class="admin-card mb-4" title="1. 模型配置池（Provider）" size="small">
      <AiProviderList @changed="handleProvidersChanged" />
    </NCard>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="2. 模型档位（Profile）" size="small">
        <div
          v-for="{ key, profile } in orderedProfiles"
          :key="key"
          class="mb-4 rounded border border-[var(--border-subtle)] p-3"
          :data-profile-key="key"
        >
          <div class="mb-3 flex items-center justify-between gap-2">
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
                <NButton size="small" type="error" ghost>删除档位</NButton>
              </template>
              <span :data-profile-delete-hint="key">{{ removeProfileConfirmText(key) }}</span>
            </NPopconfirm>
          </div>

          <NSpace :size="12" class="w-full">
            <NFormItem label="显示名称">
              <NInput
                v-model:value="profile.label"
                class="admin-field--key"
                placeholder="如 默认主力 / 轻量高速"
              />
            </NFormItem>
            <NFormItem label="主模型实例">
              <NSelect
                :value="profile.provider_id || null"
                :options="providerOptions"
                :clearable="key === DEFAULT_PROFILE_KEY"
                class="admin-field--select"
                :placeholder="key === DEFAULT_PROFILE_KEY ? '留空兼容已启用的兜底配置' : '必选主模型实例'"
                @update:value="(val: string | null) => updatePrimaryProvider(key, val)"
              />
            </NFormItem>
            <NFormItem label="备用模型实例（可选）">
              <NSelect
                :value="profile.fallback_provider_id || null"
                :options="fallbackProviderOptions(profile.provider_id)"
                clearable
                class="admin-field--select"
                placeholder="不启用自动降级"
                @update:value="(val: string | null) => updateFallbackProvider(key, val)"
              />
            </NFormItem>
            <NFormItem label="采样温度">
              <NInputNumber
                v-model:value="profile.temperature"
                class="admin-field--number"
                :min="0"
                :max="2"
                :step="0.1"
              />
            </NFormItem>
            <NFormItem label="思考深度（Effort）">
              <NSelect
                v-model:value="profile.effort"
                :options="EFFORT_OPTIONS"
                class="admin-field--select"
              />
            </NFormItem>
          </NSpace>
        </div>

        <NDivider />

        <p class="mb-2 mt-0 font-medium">新增自定义档位</p>
        <NSpace :size="12" align="end" class="w-full">
          <NFormItem label="档位标识">
            <NInput
              v-model:value="newProfileKey"
              class="admin-field--key"
              placeholder="如 fast / strong"
            />
          </NFormItem>
          <NFormItem label="显示名称">
            <NInput
              v-model:value="newProfileLabel"
              class="admin-field--key"
              placeholder="如 轻量高速"
            />
          </NFormItem>
          <NFormItem label="主模型实例">
            <NSelect
              :value="newProfileProviderId || null"
              :options="providerOptions"
              class="admin-field--select"
              placeholder="选择主模型实例"
              @update:value="(val: string | null) => { newProfileProviderId = val ?? '' }"
            />
          </NFormItem>
          <NFormItem label="采样温度">
            <NInputNumber
              v-model:value="newProfileTemp"
              class="admin-field--number"
              :min="0"
              :max="2"
              :step="0.1"
            />
          </NFormItem>
          <NFormItem label="思考深度">
            <NSelect
              v-model:value="newProfileEffort"
              :options="EFFORT_OPTIONS"
              class="admin-field--select"
            />
          </NFormItem>
          <NFormItem label=" ">
            <NButton type="primary" ghost @click="addProfile">新增档位</NButton>
          </NFormItem>
        </NSpace>
      </NCard>

      <NCard class="admin-card mb-4" title="3. 场景路由绑定（Scene Route）" size="small">
        <NAlert type="info" :bordered="false" class="mb-4">
          未单独指定的场景会自动回落到 <code>default</code> 档位。轻量任务（如改写、诊断、搜索改写）建议绑定到 <code>fast</code> 等轻量档位以降低成本和延迟。
        </NAlert>
        <div
          v-for="item in SCENE_ITEMS"
          :key="item.key"
          class="mb-3 flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border-subtle)] pb-3 last:mb-0 last:border-b-0 last:pb-0"
        >
          <div>
            <div class="font-medium">{{ item.label }} <span class="muted font-mono text-xs">({{ item.key }})</span></div>
            <div class="muted text-xs">{{ item.desc }}</div>
          </div>
          <NSelect
            :value="config.scene_routes[item.key] || ''"
            :options="routeProfileOptions"
            class="admin-field--select"
            :data-scene-route="item.key"
            @update:value="(val: string | null) => updateSceneRoute(item.key, val)"
          />
        </div>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存模型与路由配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>
