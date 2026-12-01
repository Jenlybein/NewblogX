<script setup lang="ts">
/**
 * 站点 → 图形验证码（`/site/captcha`，ADR-0033）。
 *
 * 这一页管第 12 段运行时配置 `captcha`：总开关、四个入口闸门以及图形与时效参数。
 * 字段按所选 `driver` 动态显隐，只展示当前类型真正生效的配置项。
 */
import { computed, ref } from 'vue'
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NRadioButton,
  NRadioGroup,
  NSwitch,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

const baselineSnapshot = ref('')

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('captcha', {
  loadErrorMessage: '图形验证码配置加载失败',
  saveSuccessMessage: '图形验证码配置已保存',
  saveErrorFallback: '保存失败：配置超出允许范围，请检查填入的数值',
  onLoad: (data) => {
    baselineSnapshot.value = JSON.stringify(data)
  },
})

const hasUnsavedChanges = computed(
  () => loaded.value && JSON.stringify(config.value) !== baselineSnapshot.value,
)

/** 三种驱动。文案按"读者实际看到什么"写，不写库里的类型名。 */
const DRIVER_OPTIONS = [
  { label: '字符型（字母 + 数字）', value: 'string' as const },
  { label: '算术型（两位数运算）', value: 'math' as const },
  { label: '纯数字', value: 'digit' as const },
]

/** 当前驱动决定哪些字段真的生效（界面直接隐藏不适用项）。 */
const isString = computed(() => config.value.driver === 'string')
const isMath = computed(() => config.value.driver === 'math')
const isDigit = computed(() => config.value.driver === 'digit')
/** 字符型 / 算术型才有的图形参数（噪点、干扰线、背景色）。 */
const hasTextGraphics = computed(() => isString.value || isMath.value)
/** 字符型 / 纯数字才有"字符数"（算术型的题目固定是两位数运算）。 */
const hasLength = computed(() => !isMath.value)
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">开关与入口</span>
            <AdminInfoTip
              text="总开关与四条入口闸门保存后立即生效；读者站只读取公开的开关状态，不会暴露验证码生成参数。"
            />
          </div>
        </template>
        <template #header-extra>
          <div class="card-master-switch">
            <span class="card-master-switch__label">启用图形验证码</span>
            <NSwitch
              v-model:value="config.captcha"
              aria-label="启用图形验证码"
              data-role="captcha-master-switch"
            />
          </div>
        </template>

        <div class="captcha-gate-grid">
          <div class="captcha-gate-item">
            <span class="captcha-gate-item__label">登录接口</span>
            <NSwitch
              v-model:value="config.captcha_login"
              :disabled="!config.captcha"
              aria-label="登录接口要求图形验证码"
              data-role="captcha-gate-login"
            />
          </div>
          <div class="captcha-gate-item">
            <span class="captcha-gate-item__label">发邮箱验证码</span>
            <NSwitch
              v-model:value="config.captcha_email_verify"
              :disabled="!config.captcha"
              aria-label="发邮箱验证码要求图形验证码"
              data-role="captcha-gate-email"
            />
          </div>
          <div class="captcha-gate-item">
            <span class="captcha-gate-item__label">发短信验证码</span>
            <NSwitch
              v-model:value="config.captcha_phone_verify"
              :disabled="!config.captcha"
              aria-label="发短信验证码要求图形验证码"
              data-role="captcha-gate-phone"
            />
          </div>
          <div class="captcha-gate-item">
            <div class="captcha-gate-item__meta">
              <span class="captcha-gate-item__label">注册接口</span>
              <AdminInfoTip text="仅作用于专门的注册路由；手机号注册的验证码在发码那一步校验。" />
            </div>
            <NSwitch
              v-model:value="config.captcha_register"
              :disabled="!config.captcha"
              aria-label="注册接口要求图形验证码"
              data-role="captcha-gate-register"
            />
          </div>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <div class="card-head">
            <span class="card-head__title">生成与样式</span>
            <AdminInfoTip
              text="修改有效期只影响之后新生成的图，已发到浏览器的旧图仍按生成时有效期过期。界面仅展示当前验证码类型生效的参数。"
            />
          </div>
        </template>

        <NFormItem label="验证码类型">
          <NRadioGroup v-model:value="config.driver">
            <NRadioButton
              v-for="option in DRIVER_OPTIONS"
              :key="option.value"
              :value="option.value"
              data-role="captcha-driver"
            >
              {{ option.label }}
            </NRadioButton>
          </NRadioGroup>
        </NFormItem>

        <div class="captcha-dim-grid" :class="hasLength ? 'captcha-dim-grid--4' : 'captcha-dim-grid--3'">
          <NFormItem v-if="hasLength" label="字符数">
            <NInputNumber
              v-model:value="config.length"
              class="admin-field--number"
              :min="isDigit ? 3 : 2"
              :max="8"
              data-role="captcha-length"
            />
          </NFormItem>
          <NFormItem label="图片宽度（px）">
            <NInputNumber
              v-model:value="config.width"
              class="admin-field--number"
              :min="80"
              :max="400"
              data-role="captcha-width"
            />
          </NFormItem>
          <NFormItem label="图片高度（px）">
            <NInputNumber
              v-model:value="config.height"
              class="admin-field--number"
              :min="30"
              :max="120"
              data-role="captcha-height"
            />
          </NFormItem>
          <NFormItem label="有效期（秒）">
            <NInputNumber
              v-model:value="config.expire_seconds"
              class="admin-field--number"
              :min="60"
              :max="3600"
              data-role="captcha-expire"
            />
          </NFormItem>
        </div>

        <div class="captcha-two-col">
          <NFormItem v-if="isString">
            <template #label>
              <span class="field-label-inline">
                <span>字符集</span>
                <AdminInfoTip
                  text="保存时会去掉空白与重复字符，去重后不足 2 个字符会被拒绝；默认已排除易混的 0 / O / 1 / I / L。"
                />
              </span>
            </template>
            <NInput
              v-model:value="config.source"
              class="admin-field--long"
              data-role="captcha-source"
            />
          </NFormItem>

          <NFormItem :class="{ 'captcha-col-span-full': !isString }">
            <template #label>
              <span class="field-label-inline">
                <span>填错提示文案</span>
                <AdminInfoTip text="读者填错验证码时看到的文案；留空使用内置默认文案，最多 80 个字符。" />
              </span>
            </template>
            <NInput
              v-model:value="config.fail_message"
              class="admin-field--long"
              :maxlength="80"
              placeholder="留空使用默认文案：图形验证码错误"
              data-role="captcha-fail-message"
            />
          </NFormItem>
        </div>

        <template v-if="hasTextGraphics">
          <div class="captcha-two-col">
            <NFormItem label="噪点数量">
              <NInputNumber
                v-model:value="config.noise_count"
                class="admin-field--number"
                :min="0"
                :max="10"
                data-role="captcha-noise"
              />
            </NFormItem>
            <NFormItem>
              <template #label>
                <span class="field-label-inline">
                  <span>背景色</span>
                  <AdminInfoTip text="支持 #RRGGBB 或 #RRGGBBAA 格式。" />
                </span>
              </template>
              <NInput
                v-model:value="config.bg_color"
                class="admin-field--key"
                placeholder="#RRGGBB 或 #RRGGBBAA"
                data-role="captcha-bg"
              />
            </NFormItem>
          </div>

          <div class="captcha-lines-bar">
            <div class="captcha-lines-bar__head">
              <span class="captcha-lines-bar__title">干扰线</span>
              <AdminInfoTip text="三种干扰线各自独立开关；开得越多越难识别，也越容易误判。" />
            </div>
            <div class="captcha-lines-bar__controls">
              <label class="captcha-line-toggle">
                <span>空心线</span>
                <NSwitch v-model:value="config.show_hollow_line" data-role="captcha-hollow-line" />
              </label>
              <label class="captcha-line-toggle">
                <span>泥浆线</span>
                <NSwitch v-model:value="config.show_slime_line" data-role="captcha-slime-line" />
              </label>
              <label class="captcha-line-toggle">
                <span>正弦线</span>
                <NSwitch v-model:value="config.show_sine_line" data-role="captcha-sine-line" />
              </label>
            </div>
          </div>
        </template>

        <div v-if="isDigit" class="captcha-two-col">
          <NFormItem label="最大倾斜">
            <NInputNumber
              v-model:value="config.max_skew"
              class="admin-field--number"
              :min="0"
              :max="1"
              :step="0.1"
              data-role="captcha-max-skew"
            />
          </NFormItem>
          <NFormItem label="背景点数">
            <NInputNumber
              v-model:value="config.dot_count"
              class="admin-field--number"
              :min="0"
              :max="20"
              data-role="captcha-dot-count"
            />
          </NFormItem>
        </div>
      </NCard>

      <div class="settings-footer">
        <NButton type="primary" :loading="saving" data-role="captcha-save" @click="save">
          保存图形验证码配置
        </NButton>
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

.captcha-gate-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.625rem 1.25rem;
}

.captcha-gate-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
  padding: 0.625rem 0.875rem;
}

.captcha-gate-item__meta {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.captcha-gate-item__label {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
}

.captcha-dim-grid {
  display: grid;
  gap: 0 0.875rem;
}

.captcha-dim-grid--4 {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.captcha-dim-grid--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.captcha-two-col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.captcha-col-span-full {
  grid-column: 1 / -1;
}

.captcha-dim-grid :deep(.admin-field--number),
.captcha-two-col :deep(.admin-field--number),
.captcha-two-col :deep(.admin-field--long),
.captcha-two-col :deep(.admin-field--key) {
  width: 100%;
  max-width: 100%;
}

.field-label-inline {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.captcha-lines-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
  padding: 0.625rem 0.875rem;
}

.captcha-lines-bar__head {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.captcha-lines-bar__title {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
}

.captcha-lines-bar__controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem 1.25rem;
}

.captcha-line-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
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

@media (max-width: 768px) {
  .captcha-dim-grid--4 {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .captcha-dim-grid--3 {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .captcha-gate-grid,
  .captcha-two-col,
  .captcha-dim-grid--4,
  .captcha-dim-grid--3 {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
