<script setup lang="ts">
import { NButton, NCard, NForm, NFormItem, NInputNumber, NTag } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type { AIRuntimeConfig } from '~/types/api'

type DailyLimitKey = keyof AIRuntimeConfig['daily_limits']

const QUOTA_RULE_TIP =
  '每人每自然日的调用上限，0 表示不限；管理员不受每日上限约束。计量口径为「一次模型调用算一次」，其中「文章评分」与「智能体对话（agent_chat）」均按动作级预扣：一次评分或一次提问全链路（含意图分流、长文分块与多轮工具调用）只扣 1 次，系统性失败自动返还。'

const DAILY_LIMIT_ITEMS: ReadonlyArray<{ key: DailyLimitKey; label: string; tip: string }> = [
  { key: 'scoring', label: '文章评分', tip: '投稿质量闸门与作者主动重评（按动作级预扣）' },
  { key: 'metainfo', label: '元信息', tip: '标题、摘要、分类与标签建议生成' },
  { key: 'overwrite', label: '选区改写', tip: '写作页划词流式润色改写' },
  { key: 'diagnose', label: '选区诊断', tip: '写作页划词语法与表达诊断' },
  { key: 'search_rewrite', label: '搜索改写', tip: '站内检索意图识别与关键词改写' },
  { key: 'search_answer', label: '搜索作答', tip: '基于站内检索结果的流式回答' },
  { key: 'moderation', label: '合规判定', tip: '异步文章合规机审' },
  { key: 'agent_chat', label: '智能体对话', tip: '全站右下角捏捏对话与导览（agent_chat，按动作级预扣）' },
]

const skillsExpanded = ref(false)

// 归属切片 `ai.quotas`：管理分场景日额度、超时/输入/温度默认值与全站并发运行上限；
// `scene_skills` 在此只读展示当前绑定状态，保存时由切片读-改-写原样保留。
const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('ai.quotas', {
  loadErrorMessage: '额度与策略配置加载失败',
  saveSuccessMessage: '额度与策略配置已保存',
})

const skillEntries = computed(() => {
  const raw = config.value?.scene_skills ?? {}
  return Object.entries(raw).sort(([a], [b]) => a.localeCompare(b))
})
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-quotas-card-title">
            <span>全局请求与并发保护</span>
            <AdminInfoTip text="控制单次模型请求的超时、最大输入字符数、默认采样温度与全站并发运行上限。" />
          </span>
        </template>

        <div class="ai-quotas-grid">
          <NFormItem label="请求超时（秒）" :show-feedback="false">
            <NInputNumber
              v-model:value="config.timeout_sec"
              class="admin-field--number ai-quotas-input"
              :min="1"
              :max="600"
            />
          </NFormItem>
          <NFormItem label="最大输入字符" :show-feedback="false">
            <NInputNumber
              v-model:value="config.max_input_chars"
              class="admin-field--number ai-quotas-input"
              :min="100"
            />
          </NFormItem>
          <NFormItem label="默认采样温度" :show-feedback="false">
            <NInputNumber
              v-model:value="config.temperature"
              class="admin-field--number ai-quotas-input"
              :min="0"
              :max="2"
              :step="0.1"
            />
          </NFormItem>
          <NFormItem label="最大并发运行数" :show-feedback="false">
            <NInputNumber
              v-model:value="config.max_concurrent_runs"
              class="admin-field--number ai-quotas-input"
              :min="1"
              :max="200"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-quotas-card-title">
            <span>每日分场景额度</span>
            <AdminInfoTip :text="QUOTA_RULE_TIP" :max-width="340" />
          </span>
        </template>
        <template #header-extra>
          <NTag size="small" :bordered="false">0 = 不限 · 管理员豁免</NTag>
        </template>

        <div class="ai-quotas-grid">
          <NFormItem
            v-for="item in DAILY_LIMIT_ITEMS"
            :key="item.key"
            :show-feedback="false"
          >
            <template #label>
              <span class="ai-quotas-field-label">
                <span>{{ item.label }}</span>
                <AdminInfoTip :text="item.tip" />
              </span>
            </template>
            <NInputNumber
              v-model:value="config.daily_limits[item.key]"
              class="admin-field--number ai-quotas-input"
              :min="0"
              :max="9999"
            />
          </NFormItem>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-quotas-card-title">
            <span>运行时策略 Skill 绑定</span>
            <NTag size="small" :bordered="false">只读 · {{ skillEntries.length }} 项</NTag>
            <AdminInfoTip
              text="运行时策略文本由服务端 skills/*/SKILL.md 热加载；此处仅展示当前已绑定的场景与策略清单，保存上方配置时会自动保留。"
              :max-width="320"
            />
          </span>
        </template>
        <template #header-extra>
          <NButton
            size="tiny"
            quaternary
            data-role="toggle-skill-bindings"
            :aria-expanded="skillsExpanded ? 'true' : 'false'"
            @click="skillsExpanded = !skillsExpanded"
          >
            {{ skillsExpanded ? '收起' : '展开' }}
          </NButton>
        </template>

        <div v-if="skillsExpanded" data-role="skill-bindings-list">
          <div v-if="skillEntries.length" class="ai-skills-grid">
            <div
              v-for="[scene, skills] in skillEntries"
              :key="scene"
              class="ai-skills-row"
            >
              <span class="ai-skills-row__scene">{{ scene }}</span>
              <div class="ai-skills-row__tags">
                <NTag
                  v-for="skill in skills"
                  :key="skill"
                  size="small"
                  type="info"
                  :bordered="false"
                >
                  {{ skill }}
                </NTag>
              </div>
            </div>
          </div>
          <p v-else class="muted m-0 text-xs">当前未绑定运行时策略 Skill</p>
        </div>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存额度与策略配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.ai-quotas-card-title {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
}

.ai-quotas-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
}

@media (min-width: 640px) {
  .ai-quotas-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

.ai-quotas-field-label {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.ai-quotas-input {
  width: 100%;
  max-width: none;
}

.ai-skills-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0 1.5rem;
}

@media (min-width: 768px) {
  .ai-skills-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ai-skills-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.5rem 0;
  border-bottom: 1px solid var(--color-line-faint);
}

.ai-skills-row__scene {
  color: var(--color-ink);
  font-family: var(--font-mono);
  font-size: 0.75rem;
}

.ai-skills-row__tags {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.375rem;
}
</style>
