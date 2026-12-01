<script setup lang="ts">
import { NAlert, NButton, NCard, NForm, NFormItem, NInputNumber, NSpace, NTag } from 'naive-ui'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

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
    <NAlert type="info" :bordered="false" class="mb-4">
      每人每自然日的调用上限，<strong>0 表示不限</strong>；管理员不受每日上限约束。
      计量口径为「一次模型调用算一次」，其中「文章评分」与「智能体对话（agent_chat）」均按动作级预扣：一次评分或一次提问全链路（含意图分流、长文分块与多轮工具调用）只扣 1 次，系统性失败自动返还。
    </NAlert>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="全局请求与并发保护" size="small">
        <NSpace :size="12" class="w-full">
          <NFormItem label="请求超时（秒）">
            <NInputNumber v-model:value="config.timeout_sec" class="admin-field--number" :min="1" :max="600" />
          </NFormItem>
          <NFormItem label="最大输入字符">
            <NInputNumber v-model:value="config.max_input_chars" class="admin-field--number" :min="100" />
          </NFormItem>
          <NFormItem label="默认采样温度">
            <NInputNumber v-model:value="config.temperature" class="admin-field--number" :min="0" :max="2" :step="0.1" />
          </NFormItem>
          <NFormItem label="全站最大并发运行数">
            <NInputNumber v-model:value="config.max_concurrent_runs" class="admin-field--number" :min="1" :max="200" />
          </NFormItem>
        </NSpace>
      </NCard>

      <NCard class="admin-card mb-4" title="每日分场景额度（每人/自然日）" size="small">
        <NSpace :size="12" class="w-full">
          <NFormItem label="评分（投稿闸门 / 主动重评）">
            <NInputNumber v-model:value="config.daily_limits.scoring" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="元信息（标题/摘要/标签）">
            <NInputNumber v-model:value="config.daily_limits.metainfo" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="改写（选区改写）">
            <NInputNumber v-model:value="config.daily_limits.overwrite" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="诊断（选区诊断）">
            <NInputNumber v-model:value="config.daily_limits.diagnose" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="搜索改写（检索意图）">
            <NInputNumber v-model:value="config.daily_limits.search_rewrite" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="搜索作答（检索结果回答）">
            <NInputNumber v-model:value="config.daily_limits.search_answer" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="合规判定（异步机审）">
            <NInputNumber v-model:value="config.daily_limits.moderation" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
          <NFormItem label="智能体对话（全站捏捏）">
            <NInputNumber v-model:value="config.daily_limits.agent_chat" class="admin-field--number" :min="0" :max="9999" />
          </NFormItem>
        </NSpace>
      </NCard>

      <NCard class="admin-card mb-4" title="运行时策略 Skill 绑定状态（只读）" size="small">
        <p class="muted mb-3 mt-0 text-xs">
          运行时策略文本由服务端 <code>skills/*/SKILL.md</code> 热加载；此处仅展示当前已绑定的场景与策略清单，保存上方配置时会自动保留。
        </p>
        <div v-if="skillEntries.length" class="flex flex-col gap-2">
          <div
            v-for="[scene, skills] in skillEntries"
            :key="scene"
            class="flex flex-wrap items-center gap-2"
          >
            <span class="min-w-32 font-mono text-xs">{{ scene }}</span>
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
        <p v-else class="muted m-0 text-xs">当前未绑定运行时策略 Skill</p>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存额度与策略配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>
