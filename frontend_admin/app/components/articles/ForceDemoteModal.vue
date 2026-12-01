<script setup lang="ts">
/**
 * 「强制退回草稿」确认框（票 481）。
 *
 * 两处入口（文章列表的行操作、审核任务的处置）共用，保证原因必填、二次确认、
 * 成功文案与失败提示语义一致。
 */
import { computed, ref, watch } from 'vue'
import { NButton, NInput, NModal, NSpace, useMessage } from 'naive-ui'
import { forceDemoteArticle } from '~/services/admin'

const props = defineProps<{
  show: boolean
  articleId: string
  articleTitle: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'done': []
}>()

const message = useMessage()
const reason = ref('')
const submitting = ref(false)

const canSubmit = computed(() => reason.value.trim().length > 0 && !submitting.value)

watch(
  () => props.show,
  (open) => {
    if (open) reason.value = ''
  },
)

async function submit() {
  if (!canSubmit.value) return
  submitting.value = true
  try {
    await forceDemoteArticle(props.articleId, { reason: reason.value.trim() })
    message.success('已退回草稿，并已通知作者')
    emit('update:show', false)
    emit('done')
  } catch (error) {
    message.error(error instanceof Error ? error.message : '退回失败')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    class="admin-force-demote-modal"
    style="width: min(520px, calc(100vw - 2rem))"
    title="强制退回草稿"
    @update:show="emit('update:show', $event)"
  >
    <div class="force-demote__body">
      <p class="force-demote__notice">
        将把「{{ articleTitle }}」从已发布状态<strong>强制退回草稿</strong>：
        读者立刻看不到它，作者会收到一条带原因的站内信，这次处置也会写进审核记录。
      </p>

      <NInput
        v-model:value="reason"
        type="textarea"
        :autosize="{ minRows: 3, maxRows: 6 }"
        :maxlength="300"
        show-count
        placeholder="填写退回原因（必填）：它会原样出现在作者收到的站内信里"
        data-role="force-demote-reason"
      />
    </div>

    <template #footer>
      <NSpace justify="end">
        <NButton @click="emit('update:show', false)">取消</NButton>
        <NButton
          type="error"
          :disabled="!canSubmit"
          :loading="submitting"
          data-role="force-demote-submit"
          @click="submit"
        >
          确认退回草稿
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.force-demote__body {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.force-demote__notice {
  margin: 0;
  padding: 0.75rem 0.875rem;
  border: 1px solid var(--color-danger-line);
  border-radius: var(--radius-md);
  background: var(--color-danger-soft);
  color: var(--color-ink);
  font-size: 0.8125rem;
  line-height: 1.6;
}
</style>
