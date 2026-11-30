<script setup lang="ts">
/**
 * 关键词命中处理（`/site/article-review/keywords`）：命中之后文章去哪。
 *
 * 2026-11-28 从词表页的「命中词自动处置」卡搬来，成为「文章审核设置」的子页。
 *
 * 为什么单独一页：它写的是 content_filter 段的 `auto_dispose`，而那个段还归词表页
 * 所有（词表 / 白名单 / 保留期）。一页两段 → 一个页面只能碰一段是 ADR-0029 的原则，
 * 于是把"命中之后怎么处置"（发布决策）与"词表长什么样"（内容素材）分开住。
 *
 * 三档语义（串行链路的第①环）：命中且非「放行」时，后面的质量评分与 AI 合规判定
 * **全部短路**，不再花钱 —— 结论已经定了。
 */
import {
  NButton,
  NCard,
  NForm,
  NFormItem,
  NSelect,
} from "naive-ui";

import { useRuntimeSectionEditor } from "~/composables/useRuntimeSectionEditor";
import type {
  CommentHitDisposition,
  HitDisposition,
  WatchHitDisposition,
} from "~/types/api";
import { normalizeAutoDispose } from "~/utils/runtimeConfigOwnership";

const blockAction = ref<HitDisposition>("release");
const watchAction = ref<WatchHitDisposition>("release");
/** 评论命中拦截词时的处置：放行（打星照发）/ 拒收。 */
const commentAction = ref<CommentHitDisposition>("release");

/** 拦截词三档。每档的落点必须写清，否则"退回草稿"与"禁用"没人分得清。 */
const BLOCK_OPTIONS: Array<{
  label: string;
  value: HitDisposition;
  description: string;
}> = [
  {
    label: "放行（打星后照常发布）",
    value: "release",
    description: "命中词替换成等长 *，文本照常入库，继续走质量与 AI 合规判定。",
  },
  {
    label: "退回草稿",
    value: "draft",
    description: "文章落草稿、作者改完可重投；提交配额不归还；不再评质量、不走 AI。",
  },
  {
    label: "禁用文章（落已拒绝）",
    value: "reject",
    description: "文章落「已拒绝」且不可改；不再评质量、不走 AI；读者看不到。",
  },
];

/** 观察词两档：观察档是误报代价低的词，不设重罚。 */
const WATCH_OPTIONS: Array<{
  label: string;
  value: WatchHitDisposition;
  description: string;
}> = [
  {
    label: "放行（打星后照常发布）",
    value: "release",
    description: "命中词替换成等长 *，文本照常入库并继续后续链路。",
  },
  {
    label: "退回草稿",
    value: "draft",
    description: "文章落草稿，作者改完可重投；不再评质量、不走 AI。",
  },
];

/** 评论只有两档语义：评论没有草稿态，也没有申诉通道 ——「退回草稿」对它等于拒收。 */
const COMMENT_OPTIONS: Array<{
  label: string;
  value: CommentHitDisposition;
  description: string;
}> = [
  {
    label: "放行（打星后照常发布）",
    value: "release",
    description: "命中词替换成等长 *，评论照常入库并通知对方。",
  },
  {
    label: "拒收（提示作者修改）",
    value: "reject",
    description: "评论不入库、不发通知，作者看到「评论里包含不允许发布的内容」。",
  },
];

const blockDescription = computed(
  () => BLOCK_OPTIONS.find((o) => o.value === blockAction.value)?.description ?? "",
);
const commentDescription = computed(
  () => COMMENT_OPTIONS.find((o) => o.value === commentAction.value)?.description ?? "",
);
const watchDescription = computed(
  () => WATCH_OPTIONS.find((o) => o.value === watchAction.value)?.description ?? "",
);

const { loading, saving, loaded, save } = useRuntimeSectionEditor(
  "content_filter.auto_dispose",
  {
    loadErrorMessage: "关键词命中处理加载失败",
    saveSuccessMessage: "关键词命中处理已保存，下一次提交即生效",
    onLoad: (config) => {
      // 老库的段里可能没有这一段：三键统一经 normalizeAutoDispose 兜 release（含 comment_action）。
      const normalized = normalizeAutoDispose(config.auto_dispose);
      blockAction.value = normalized.block_action as HitDisposition;
      watchAction.value = normalized.watch_action as WatchHitDisposition;
      commentAction.value = normalized.comment_action as CommentHitDisposition;
    },
    prepare: (draft) => ({
      ...draft,
      auto_dispose: {
        block_action: blockAction.value,
        watch_action: watchAction.value,
        comment_action: commentAction.value,
      },
    }),
  },
);
</script>

<template>
  <div class="admin-settings-panel">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="拦截词命中" size="small">
        <NFormItem label="拦截词（明确违法 / 高危）命中时">
          <NSelect
            v-model:value="blockAction"
            class="admin-field--select"
            :options="BLOCK_OPTIONS"
            data-role="hit-disposition-block"
          />
        </NFormItem>
        <div class="admin-field-help">{{ blockDescription }}</div>
      </NCard>

      <NCard class="admin-card mb-4" title="观察词命中" size="small">
        <NFormItem label="观察词（推广话术为主）命中时">
          <NSelect
            v-model:value="watchAction"
            class="admin-field--select"
            :options="WATCH_OPTIONS"
            data-role="hit-disposition-watch"
          />
        </NFormItem>
        <div class="admin-field-help">{{ watchDescription }}</div>
      </NCard>

      <NCard class="admin-card mb-4" title="评论命中" size="small">
        <NFormItem label="评论命中拦截词时">
          <NSelect
            v-model:value="commentAction"
            class="admin-field--select"
            :options="COMMENT_OPTIONS"
            data-role="hit-disposition-comment"
          />
        </NFormItem>
        <div class="admin-field-help">{{ commentDescription }}</div>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save"
        >保存命中处理</NButton
      >
    </NForm>
    <div v-else class="admin-empty">
      {{ loading ? "配置加载中" : "配置加载失败，刷新页面重试" }}
    </div>
  </div>
</template>

