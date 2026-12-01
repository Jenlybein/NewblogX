<script setup lang="ts">
/**
 * 文章发布（`/content/publish`）：只改 site 段 `article` 块的**发布与展示**字段。
 *
 * 2026-11-27 拆页（ADR-0029 第三版）：这一页只剩"谁能发、发出来对谁可见"三个开关与标签上限；
 * 内容审核 / 投稿配额 / 发布质量闸门在「站点配置 → 内容修改与发布 → 文章审核设置」
 * （`/site/article-review`）。两页共写同一个 `article` 块，保存走**字段级补丁**，
 * 兄弟页的字段原样保留。
 */
import {
  NButton,
  NCard,
  NForm,
  NInputNumber,
  NSwitch,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'

/** 标签上限的兜底值与后端 site_default_settings.yaml 的默认值一致。 */
const DEFAULT_MAX_TAGS = 5

/** 老库合并默认值之前这一段可能缺键，表单不能因为 undefined 整页炸掉。 */
const maxTags = ref(DEFAULT_MAX_TAGS)

/**
 * 合法区间（与后端 `domain.NormalizeTagLimit` 一致：1–20，越界回落默认 5）。
 */
function clampTagLimit(value: number): number {
  if (!Number.isFinite(value) || value < 1) return DEFAULT_MAX_TAGS
  if (value > 20) return DEFAULT_MAX_TAGS
  return Math.trunc(value)
}

const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor(
  'site.article.publish',
  {
    loadErrorMessage: '文章发布配置加载失败',
    saveSuccessMessage: '文章发布配置已保存',
    onLoad: (current) => {
      maxTags.value = clampTagLimit(
        current.article?.max_tags_per_article ?? DEFAULT_MAX_TAGS,
      )
    },
    prepare: draft => ({
      ...draft,
      article: {
        ...draft.article,
        max_tags_per_article: clampTagLimit(maxTags.value),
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
          <span class="publish-card-title">
            <span>发布权限与约束</span>
            <AdminInfoTip
              text="以下发布与展示开关仅针对普通用户（非管理员）；管理员始终不受限制。审核规则与质量闸门独立位于「文章审核设置」，两页互不覆盖。"
              :max-width="320"
            />
          </span>
        </template>

        <SettingRow
          label="允许非管理员发布文章"
          tip="关闭后普通用户无法提交发布文章。"
        >
          <NSwitch v-model:value="config.article.allow_non_admin_publish" />
        </SettingRow>

        <SettingRow
          label="允许非管理员创建草稿"
          tip="发布与草稿两个开关均关闭时，普通用户仅可查看和删除存量草稿，不能新建、保存或发布。"
        >
          <NSwitch v-model:value="config.article.allow_non_admin_draft" />
        </SettingRow>

        <SettingRow
          label="显示非管理员发布文章"
          tip="关闭后读者站公开列表不再展示普通用户发布的文章。"
        >
          <NSwitch v-model:value="config.article.show_non_admin_articles" />
        </SettingRow>

        <SettingRow
          label="单篇文章最多可选标签数"
          tip="作者在写稿页选标签超出该上限会被拦住（1–20，默认 5）；标签词库请在「标签管理」维护。"
          :bordered="false"
        >
          <NInputNumber
            v-model:value="maxTags"
            class="admin-field--number"
            :min="1"
            :max="20"
          />
        </SettingRow>

        <p class="publish-footer-note">
          免审核、投稿配额与发布质量闸门请在
          <NuxtLink to="/site/article-review" class="publish-footer-link">文章审核设置</NuxtLink>
          中调整。
        </p>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存文章发布配置</NButton>
    </NForm>
    <div v-else class="admin-empty">
      {{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}
    </div>
  </div>
</template>

<style scoped>
.publish-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.publish-footer-note {
  margin: 0.75rem 0 0;
  padding-top: 0.625rem;
  border-top: 1px solid var(--color-line-faint);
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.6;
}

.publish-footer-link {
  color: var(--color-link);
  text-decoration: none;
}

@media (hover: hover) and (pointer: fine) {
  .publish-footer-link:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
}
</style>
