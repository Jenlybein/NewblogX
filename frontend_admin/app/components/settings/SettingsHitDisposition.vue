<script setup lang="ts">
/**
 * 关键词命中处理（`/site/article-review/keywords`）：命中之后文章/评论去哪。
 *
 * 三档语义（串行链路的第①环）：命中且非「放行」时，后面的质量评分与 AI 合规判定
 * **全部短路**，不再花钱 —— 结论已经定了。
 */
import {
  NButton,
  NCard,
  NForm,
  NSelect,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import SettingRow from '~/components/admin/SettingRow.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type {
  CommentHitDisposition,
  HitDisposition,
  WatchHitDisposition,
} from '~/types/api'
import { normalizeAutoDispose } from '~/utils/runtimeConfigOwnership'

const blockAction = ref<HitDisposition>('release')
const watchAction = ref<WatchHitDisposition>('release')
/** 评论命中拦截词时的处置：放行（打星照发）/ 拒收。 */
const commentAction = ref<CommentHitDisposition>('release')

const BLOCK_OPTIONS: Array<{
  label: string
  value: HitDisposition
  description: string
}> = [
  {
    label: '放行（打星后照常发布）',
    value: 'release',
    description: '命中词替换成等长 *，文本照常入库，继续走质量与 AI 合规判定。',
  },
  {
    label: '退回草稿',
    value: 'draft',
    description: '文章落草稿、作者改完可重投；提交配额不归还；不再评质量、不走 AI。',
  },
  {
    label: '禁用文章（落已拒绝）',
    value: 'reject',
    description: '文章落「已拒绝」且不可改；不再评质量、不走 AI；读者看不到。',
  },
]

const WATCH_OPTIONS: Array<{
  label: string
  value: WatchHitDisposition
  description: string
}> = [
  {
    label: '放行（打星后照常发布）',
    value: 'release',
    description: '命中词替换成等长 *，文本照常入库并继续后续链路。',
  },
  {
    label: '退回草稿',
    value: 'draft',
    description: '文章落草稿，作者改完可重投；不再评质量、不走 AI。',
  },
]

const COMMENT_OPTIONS: Array<{
  label: string
  value: CommentHitDisposition
  description: string
}> = [
  {
    label: '放行（打星后照常发布）',
    value: 'release',
    description: '命中词替换成等长 *，评论照常入库并通知对方。',
  },
  {
    label: '拒收（提示作者修改）',
    value: 'reject',
    description: '评论不入库、不发通知，作者看到「评论里包含不允许发布的内容」。',
  },
]

const blockDescription = computed(
  () => BLOCK_OPTIONS.find(o => o.value === blockAction.value)?.description ?? '',
)
const watchDescription = computed(
  () => WATCH_OPTIONS.find(o => o.value === watchAction.value)?.description ?? '',
)
const commentDescription = computed(
  () => COMMENT_OPTIONS.find(o => o.value === commentAction.value)?.description ?? '',
)

const { loading, saving, loaded, save } = useRuntimeSectionEditor(
  'content_filter.auto_dispose',
  {
    loadErrorMessage: '关键词命中处理加载失败',
    saveSuccessMessage: '关键词命中处理已保存，下一次提交即生效',
    onLoad: (config) => {
      // 老库的段里可能没有这一段：三键统一经 normalizeAutoDispose 兜 release（含 comment_action）。
      const normalized = normalizeAutoDispose(config.auto_dispose)
      blockAction.value = normalized.block_action as HitDisposition
      watchAction.value = normalized.watch_action as WatchHitDisposition
      commentAction.value = normalized.comment_action as CommentHitDisposition
    },
    prepare: draft => ({
      ...draft,
      auto_dispose: {
        block_action: blockAction.value,
        watch_action: watchAction.value,
        comment_action: commentAction.value,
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
          <span class="hit-card-title">
            <span>关键词命中处理</span>
            <AdminInfoTip
              text="串行审核链路第 ① 环：文章命中关键词且处置不为「放行」时，后续质量评分与 AI 合规判定全部短路。词表维护在「内容过滤 → 关键词过滤」，两页互不覆盖。"
              :max-width="320"
            />
          </span>
        </template>

        <SettingRow
          label="拦截词命中"
          tip="明确违法 / 高危词命中文章时的自动处置。"
          :description="blockDescription"
        >
          <NSelect
            v-model:value="blockAction"
            class="admin-field--select hit-select"
            :options="BLOCK_OPTIONS"
            data-role="hit-disposition-block"
          />
        </SettingRow>

        <SettingRow
          label="观察词命中"
          tip="推广话术等观察档词汇命中文章时的自动处置（误报代价低，不设禁用）。"
          :description="watchDescription"
        >
          <NSelect
            v-model:value="watchAction"
            class="admin-field--select hit-select"
            :options="WATCH_OPTIONS"
            data-role="hit-disposition-watch"
          />
        </SettingRow>

        <SettingRow
          label="评论命中拦截词"
          tip="评论无草稿态与申诉通道，仅支持放行打星或直接拒收。"
          :description="commentDescription"
          :bordered="false"
        >
          <NSelect
            v-model:value="commentAction"
            class="admin-field--select hit-select"
            :options="COMMENT_OPTIONS"
            data-role="hit-disposition-comment"
          />
        </SettingRow>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存命中处理</NButton>
    </NForm>
    <div v-else class="admin-empty">
      {{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}
    </div>
  </div>
</template>

<style scoped>
.hit-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.hit-select {
  width: 240px;
  min-width: 200px;
  max-width: 100%;
}

@media (max-width: 640px) {
  .hit-select {
    width: 100%;
    min-width: 0;
  }
}
</style>
