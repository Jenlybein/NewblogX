<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NInputNumber,
  NRadio,
  NRadioGroup,
  NSlider,
  NSwitch,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import {
  DECO_NUMBER_PARAMS,
  HOME_TRAIL_OPTIONS,
  clampDecoParam,
  defaultDecoConfig,
  interpretDecoParamInput,
  normalizeDecoConfig,
} from '~/utils/decoParams'

/** 元数据数组的元素类型：`key` 是字面量联合，能直接索引 `DecoCharmConfig`。 */
type DecoNumberParam = (typeof DECO_NUMBER_PARAMS)[number]

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('deco', {
  hydrate: normalizeDecoConfig,
  prepare: normalizeDecoConfig,
  loadErrorMessage: '装饰配置加载失败',
  saveSuccessMessage: '装饰配置已保存',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)

/**
 * 每个参数最近一次「数字被改过」的可见反馈（键是参数 key）。
 *
 * 滑块本身只会吐出区间内的值，所以它不产生提示；数字框可以被粘贴、被
 * devtools 改、被旧版本页面填上越界值，夹回/回落时必须让管理员当场看见。
 */
const clampNotices = ref<Record<string, string>>({})

/** 范围、单位、默认值、整数精度一律来自 utils/decoParams，表单不自己写数字。 */
const numberParams = DECO_NUMBER_PARAMS

function setClampNotice(key: string, notice: string | null) {
  const next = Object.fromEntries(
    Object.entries(clampNotices.value).filter(([existingKey]) => existingKey !== key),
  )
  if (notice) next[key] = notice
  clampNotices.value = next
}

/**
 * 滑块 → 数字：滑块只吐合法区间内的值，但仍走一次钳位，保证步长取整
 * （例如 0.001 档的阻尼）不会把长浮点写进配置。
 */
function onSliderUpdate(param: DecoNumberParam, value: number) {
  config.value.charm[param.key] = clampDecoParam(value, param)
  setClampNotice(param.key, null)
}

/**
 * 数字 → 滑块：两者读同一个 `config.charm[param.key]`，写回后滑块立即跟上。
 * 越界/非法输入由 `interpretDecoParamInput` 夹回并返回一句可见提示。
 */
function onNumberUpdate(param: DecoNumberParam, value: number | null) {
  const result = interpretDecoParamInput(value, param)
  config.value.charm[param.key] = result.value
  setClampNotice(param.key, result.notice)
}

/**
 * 「恢复默认」：把整张表单填回规范的十三个默认值（开关 + 十二个数值）。
 *
 * 刻意**不自动保存** —— 恢复默认只是把表单改成一个已知良好的起点，
 * 是否落库仍由管理员按「保存装饰配置」决定。这里只写本地 ref，不碰接口。
 */
function resetDefaults() {
  config.value = defaultDecoConfig()
  clampNotices.value = {}
}
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">首屏指针尾迹</span>
            <AdminInfoTip
              text="装饰仅影响视觉效果，不影响功能。像素尾迹为默认，切回指针墨流即原烟雾效果；保存后读者下一次页面请求即生效。"
            />
          </div>
        </template>

        <NRadioGroup v-model:value="config.home_trail" class="deco-trail-group">
          <NRadio v-for="option in HOME_TRAIL_OPTIONS" :key="option.value" :value="option.value">
            {{ option.label }}
          </NRadio>
        </NRadioGroup>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">光标挂件</span>
            <AdminInfoTip
              text="一条把站标系在指针上的挂绳：不响应点击、不进 Tab 序列、读屏忽略，仅在精确指针桌面设备出现且遵循系统「减少动态」。关闭后读者站不再挂载该层或加载站标素材。"
            />
          </div>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用光标挂件</span>
            <NSwitch
              v-model:value="config.charm.enable"
              aria-label="启用光标挂件"
              data-role="deco-charm-enable"
            />
          </div>
        </template>

        <div v-if="config.charm.enable" class="deco-params-grid">
          <!-- 十二项数值输入由同一份元数据驱动：标签 / 单位 / 范围 / 步长 / 说明
               都在 utils/decoParams 里，每项均为「滑块 + 数字框」双输入。 -->
          <NFormItem
            v-for="param in numberParams"
            :key="param.key"
            :show-feedback="Boolean(clampNotices[param.key])"
            :validation-status="clampNotices[param.key] ? 'error' : undefined"
            class="deco-param-item"
          >
            <template #label>
              <span class="deco-param-label">
                <span>{{ param.label }}</span>
                <AdminInfoTip :text="param.hint" />
              </span>
            </template>

            <div class="deco-param-row">
              <NSlider
                class="deco-param-slider"
                :value="config.charm[param.key]"
                :min="param.min"
                :max="param.max"
                :step="param.step"
                :data-param="param.key"
                :aria-label="param.label"
                @update:value="(value: number) => onSliderUpdate(param, value)"
              />
              <NInputNumber
                :value="config.charm[param.key]"
                :min="param.min"
                :max="param.max"
                :step="param.step"
                :precision="param.precision"
                :update-value-on-input="false"
                :data-param="param.key"
                :aria-label="param.label"
                class="deco-number-input"
                @update:value="(value: number | null) => onNumberUpdate(param, value)"
              >
                <template #suffix>
                  <span class="deco-number-input__unit">{{ param.unit }}</span>
                </template>
              </NInputNumber>
            </div>

            <template v-if="clampNotices[param.key]" #feedback>
              <span class="deco-clamp-notice" data-clamp-notice>
                {{ clampNotices[param.key] }}
              </span>
            </template>
          </NFormItem>
        </div>

        <p v-else class="deco-collapsed-note" data-role="deco-charm-collapsed">
          光标挂件已关闭，开启右上角开关可展开 12 项挂件物理与视觉参数。
        </p>
      </NCard>

      <div class="deco-actions">
        <NButton type="primary" :loading="saving" @click="save">保存装饰配置</NButton>
        <!-- 只填表单、不保存：恢复默认之后管理员仍要自己按保存。 -->
        <NButton quaternary :disabled="saving" @click="resetDefaults">恢复默认</NButton>
        <span v-if="hasUnsavedChanges" class="settings-dirty-hint" data-role="unsaved-indicator">
          有未保存改动
        </span>
      </div>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.card-head {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.card-head__title {
  color: var(--color-ink);
  font-weight: 600;
}

.card-master-switch {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.card-master-switch__label {
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
}

.deco-trail-group {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem 1.5rem;
}

.deco-params-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.25rem 1.5rem;
}

.deco-param-label {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

/* 滑块与数字框并排：滑块负责粗调，数字框负责精确值。 */
.deco-param-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  width: 100%;
}

/* 滑块占剩余宽度，留出可读下限。 */
.deco-param-slider {
  flex: 1 1 auto;
  min-width: 100px;
}

/* 数字输入固定可读宽度，含单位后缀。 */
.deco-number-input {
  width: 120px;
  flex: none;
}

/* 单位后缀走次级墨色，不抢输入框里的数字。 */
.deco-number-input__unit {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

/* 越界夹回的反馈走 #feedback 槽并用高对比危险文字 token。 */
.deco-clamp-notice {
  color: var(--color-danger-ink);
  font-size: 0.75rem;
  line-height: 1.5;
}

.deco-collapsed-note {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  line-height: 1.6;
}

/* 保存与「恢复默认」并排。 */
.deco-actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.settings-dirty-hint {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

@media (max-width: 720px) {
  .deco-params-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
