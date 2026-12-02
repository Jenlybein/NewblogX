<script setup lang="ts">
/**
 * 文章审核设置 · 审核规则（`/site/article-review`）：机器判据的唯一配置入口。
 *
 * 写 site 段的 `article` 块，与「文章发布」页共用这一段，保存走**字段级补丁**。
 * 命中词处置住「关键词命中处理」子页（写 content_filter 段）。
 */
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NInputNumber,
  NSelect,
  NSwitch,
  NTag,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type {
  AiFailureAction,
  QualityGateConfig,
  SiteRuntimeConfig,
} from '~/types/api'

// 闸门默认值与后端 site_default_settings.yaml 一致：实际放行线 = pass_score + gray_band_width。
const DEFAULT_QUALITY_GATE: QualityGateConfig = {
  enabled: false,
  pass_score: 50,
  gray_band_width: 2,
  band_poor_max: 30,
  band_unqualified_max: 59,
  band_normal_max: 80,
  band_good_max: 89,
}

const qualityGate = ref<QualityGateConfig>({ ...DEFAULT_QUALITY_GATE })
const submitDailyMax = ref(15)
/** 文章质量评分总开关（默认开）。 */
const scoreEnabled = ref(true)
/** AI 合规判定开关（默认开）。 */
const aiComplianceEnabled = ref(true)
/** AI 不可用 / 失败时的落点（默认 manual）。 */
const aiFailureAction = ref<AiFailureAction>('manual')

const AI_FAILURE_OPTIONS: Array<{
  label: string
  value: AiFailureAction
  description: string
}> = [
  {
    label: '转人工',
    value: 'manual',
    description: '进审核队列等人处理。作者要等，但误判不会落在他头上。',
  },
  {
    label: '保持待可见，次日重投',
    value: 'hold',
    description: '读者看不到，第二天自动重试。不需要人，但要等到明天。',
  },
  {
    label: '退回草稿',
    value: 'draft',
    description: '作者会收到「审核服务暂时不可用」的通知，可立刻重投。',
  },
  {
    label: '直接放行',
    value: 'release',
    description: '临时兜底：文章没有合规结论，事后自动撤下对它不生效。',
  },
]

/** 质量评分关掉时闸门必然关（后端强写），置灰提示但不隐藏。 */
const gateEditable = computed(() => scoreEnabled.value)

const aiFailureHint = computed(
  () =>
    AI_FAILURE_OPTIONS.find(o => o.value === aiFailureAction.value)?.description ?? '',
)

const publishLine = computed(
  () => qualityGate.value.pass_score + qualityGate.value.gray_band_width,
)

function clampScore(value: number, min = 0, max = 100): number {
  if (!Number.isFinite(value)) return min
  return Math.min(max, Math.max(min, value))
}

interface QualityBandSegment {
  key: 'poor' | 'unqualified' | 'normal' | 'good' | 'excellent'
  label: string
  range: string
  width: number
}

const qualityBandSegments = computed<QualityBandSegment[]>(() => {
  const b1 = clampScore(qualityGate.value.band_poor_max)
  const b2 = clampScore(qualityGate.value.band_unqualified_max, b1, 100)
  const b3 = clampScore(qualityGate.value.band_normal_max, b2, 100)
  const b4 = clampScore(qualityGate.value.band_good_max, b3, 100)
  return [
    { key: 'poor', label: '较差', range: `0–${b1}`, width: b1 },
    { key: 'unqualified', label: '不合格', range: `${b1 + 1}–${b2}`, width: Math.max(0, b2 - b1) },
    { key: 'normal', label: '常规', range: `${b2 + 1}–${b3}`, width: Math.max(0, b3 - b2) },
    { key: 'good', label: '优质', range: `${b3 + 1}–${b4}`, width: Math.max(0, b4 - b3) },
    { key: 'excellent', label: '精选', range: `${b4 + 1}–100`, width: Math.max(0, 100 - b4) },
  ]
})

const publishLinePercent = computed(() => clampScore(publishLine.value, 0, 100))

function syncFromSnapshot(snapshot: SiteRuntimeConfig) {
  qualityGate.value = {
    ...DEFAULT_QUALITY_GATE,
    ...(snapshot.article?.quality_gate ?? {}),
  }
  submitDailyMax.value = snapshot.article?.submit_daily_max ?? 15
  scoreEnabled.value = snapshot.article?.score_enabled ?? true
  aiComplianceEnabled.value = snapshot.article?.ai_compliance_enabled ?? true
  aiFailureAction.value =
    (snapshot.article?.ai_failure_action as AiFailureAction | undefined) ?? 'manual'
}

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor(
  'site.article.review',
  {
    loadErrorMessage: '文章审核设置加载失败',
    saveSuccessMessage: '文章审核设置已保存',
    onLoad: syncFromSnapshot,
    prepare: draft => ({
      ...draft,
      article: {
        ...draft.article,
        quality_gate: { ...qualityGate.value },
        submit_daily_max: submitDailyMax.value,
        score_enabled: scoreEnabled.value,
        ai_compliance_enabled: aiComplianceEnabled.value,
        ai_failure_action: aiFailureAction.value,
      },
    }),
  },
)
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="review-card-title">
            <span>审核流程与配额</span>
            <AdminInfoTip
              text="控制文章免审核开关、质量评分总闸、AI 合规判定与每日投稿配额；关键词命中处置请在子页「关键词命中处理」单独配置。"
              :max-width="320"
            />
          </span>
        </template>

        <SettingRow
          label="文章免审核"
          tip="跳过全部机器判据直接发布（临时放行手段）。评论不再有独立审核。"
        >
          <NSwitch v-model:value="config.article.skip_examining" />
        </SettingRow>

        <SettingRow
          label="开启质量评分"
          tip="关闭后不再打分：读者站与写稿页不显示分数，审核队列「风险」列显示「未评估」，发布质量闸门随之关闭。历史评分仍保留在库中。"
          data-label="开启质量评分"
        >
          <NSwitch v-model:value="scoreEnabled" data-role="review-score-enabled" />
        </SettingRow>

        <SettingRow
          label="启用 AI 合规判定"
          tip="关闭后质量过线即可见，但本篇不留合规结论（审核页「合规」列显示「未判定」）。"
        >
          <NSwitch v-model:value="aiComplianceEnabled" />
        </SettingRow>

        <SettingRow
          label="AI 不可用 / 失败落点"
          tip="AI 合规判定超时或模型不可用时的兜底处置策略。"
          :description="aiFailureHint"
        >
          <NSelect
            v-model:value="aiFailureAction"
            class="admin-field--select review-select"
            :options="AI_FAILURE_OPTIONS"
            :disabled="!aiComplianceEnabled"
          />
        </SettingRow>

        <SettingRow
          label="每日投稿上限"
          tip="每个普通用户每自然日可提交次数。被打回也计一次；系统故障不计；管理员不受限。"
          :bordered="false"
        >
          <NInputNumber
            v-model:value="submitDailyMax"
            class="admin-field--number"
            :min="1"
            :max="9999"
          />
        </SettingRow>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="review-card-title">
            <span>发布质量闸门</span>
            <AdminInfoTip
              :text="`木桶判定：总分需达到 ${publishLine} 分（及格线 + 灰带宽度），且六个评分维度各自不低于 ${qualityGate.pass_score} 分。开启前必须先开启质量评分并保证 AI 可用。`"
              :max-width="320"
            />
          </span>
        </template>
        <template #header-extra>
          <NTag
            size="small"
            :type="gateEditable && qualityGate.enabled ? 'success' : 'default'"
            :bordered="false"
            data-role="quality-gate-publish-line"
          >
            实际放行线 >= {{ publishLine }} 分
          </NTag>
        </template>

        <SettingRow
          label="开启质量闸门"
          :description="
            !gateEditable
              ? '文章质量评分已关闭，保存时闸门将随之关闭；如需重开请先打开「开启质量评分」。'
              : `总分 >= ${publishLine} 分且六维均 >= ${qualityGate.pass_score} 分自动过线`
          "
          data-label="开启质量闸门"
        >
          <NSwitch
            v-model:value="qualityGate.enabled"
            :disabled="!gateEditable"
            data-role="review-quality-gate"
          />
        </SettingRow>

        <div class="review-gate-thresholds">
          <NFormItem :show-feedback="false">
            <template #label>
              <span class="review-field-label">
                <span>及格线</span>
                <AdminInfoTip text="同时作为六个评分维度各自的最低下限（0–100）。" />
              </span>
            </template>
            <NInputNumber
              v-model:value="qualityGate.pass_score"
              class="admin-field--number review-input-full"
              data-role="quality-gate-pass-score"
              :min="0"
              :max="100"
            />
          </NFormItem>

          <NFormItem :show-feedback="false">
            <template #label>
              <span class="review-field-label">
                <span>灰带宽度</span>
                <AdminInfoTip text="实际放行线 = 及格线 + 灰带宽度，用于缓冲评分边界波动（0–20）。" />
              </span>
            </template>
            <NInputNumber
              v-model:value="qualityGate.gray_band_width"
              class="admin-field--number review-input-full"
              data-role="quality-gate-gray-band"
              :min="0"
              :max="20"
            />
          </NFormItem>
        </div>

        <div class="review-band-viz" data-role="quality-gate-band-bar">
          <div class="review-band-viz__head">
            <span class="review-band-viz__title">分数档位区间（0–100）</span>
            <span class="review-band-viz__scale">放行线 {{ publishLine }} 分</span>
          </div>
          <div class="review-band-bar">
            <div
              v-for="seg in qualityBandSegments"
              :key="seg.key"
              :data-band-segment="seg.key"
              class="review-band-bar__seg"
              :class="`review-band-bar__seg--${seg.key}`"
              :style="{ width: `${seg.width}%` }"
              :title="`${seg.label}（${seg.range} 分）`"
            >
              <span v-if="seg.width >= 12" class="review-band-bar__text">{{ seg.label }}</span>
            </div>
            <span
              class="review-band-bar__marker"
              :style="{ left: `${publishLinePercent}%` }"
              :title="`实际放行线：${publishLine} 分`"
            />
          </div>
          <div class="review-band-legend">
            <span
              v-for="seg in qualityBandSegments"
              :key="seg.key"
              class="review-band-legend__item"
            >
              <span class="review-band-legend__dot" :class="`review-band-bar__seg--${seg.key}`" />
              <span>{{ seg.label }} {{ seg.range }}</span>
            </span>
          </div>
        </div>

        <div class="review-band-grid">
          <NFormItem label="较差上限" :show-feedback="false">
            <NInputNumber
              v-model:value="qualityGate.band_poor_max"
              class="admin-field--number review-input-full"
              :min="0"
              :max="100"
            />
          </NFormItem>
          <NFormItem label="不合格上限" :show-feedback="false">
            <NInputNumber
              v-model:value="qualityGate.band_unqualified_max"
              class="admin-field--number review-input-full"
              :min="0"
              :max="100"
            />
          </NFormItem>
          <NFormItem label="常规上限" :show-feedback="false">
            <NInputNumber
              v-model:value="qualityGate.band_normal_max"
              class="admin-field--number review-input-full"
              :min="0"
              :max="100"
            />
          </NFormItem>
          <NFormItem label="优质上限" :show-feedback="false">
            <NInputNumber
              v-model:value="qualityGate.band_good_max"
              class="admin-field--number review-input-full"
              :min="0"
              :max="100"
            />
          </NFormItem>
        </div>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存文章审核设置</NButton>
    </NForm>
    <div v-else class="admin-empty">
      {{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}
    </div>
  </div>
</template>

<style scoped>
.review-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.review-field-label {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.review-select {
  width: 240px;
  min-width: 200px;
  max-width: 100%;
}

@media (max-width: 640px) {
  .review-select {
    width: 100%;
    min-width: 0;
  }
}

.review-input-full {
  width: 100%;
  max-width: none;
}

.review-gate-thresholds {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
  margin-top: 0.875rem;
}

@media (max-width: 520px) {
  .review-gate-thresholds {
    grid-template-columns: minmax(0, 1fr);
  }
}

.review-band-viz {
  margin-top: 1rem;
  padding: 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-surface);
}

.review-band-viz__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
  font-size: 0.75rem;
}

.review-band-viz__title {
  color: var(--color-ink-muted);
  font-weight: 500;
}

.review-band-viz__scale {
  color: var(--color-ink);
  font-family: var(--font-mono);
  font-variant-numeric: tabular-nums;
}

.review-band-bar {
  position: relative;
  display: flex;
  height: 1.5rem;
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
}

.review-band-bar__seg {
  display: flex;
  min-width: 0;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  border-right: 1px solid var(--color-line-faint);
  font-size: 0.6875rem;
  font-weight: 500;
  white-space: nowrap;
}

.review-band-bar__seg:last-of-type {
  border-right: 0;
}

.review-band-bar__seg--poor {
  background: var(--color-danger-soft);
  color: var(--color-danger-ink);
}

.review-band-bar__seg--unqualified {
  background: var(--color-highlight);
  color: var(--color-ink);
}

.review-band-bar__seg--normal {
  background: var(--color-bg-subtle);
  color: var(--color-ink-muted);
}

.review-band-bar__seg--good {
  background: var(--color-focus-soft);
  color: var(--color-ink);
}

.review-band-bar__seg--excellent {
  background: color-mix(in srgb, var(--color-ink) 16%, var(--color-surface));
  color: var(--color-ink);
}

.review-band-bar__text {
  padding: 0 0.25rem;
  overflow: hidden;
  text-overflow: ellipsis;
}

.review-band-bar__marker {
  position: absolute;
  top: 0;
  bottom: 0;
  width: 2px;
  background: var(--color-ink);
  pointer-events: none;
  transform: translateX(-1px);
}

.review-band-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem 0.875rem;
  margin-top: 0.5rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
}

.review-band-legend__item {
  display: inline-flex;
  align-items: center;
  gap: 0.3125rem;
}

.review-band-legend__dot {
  display: inline-block;
  width: 0.5rem;
  height: 0.5rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-pill);
}

.review-band-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.75rem;
  margin-top: 0.875rem;
}

@media (min-width: 640px) {
  .review-band-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}
</style>
