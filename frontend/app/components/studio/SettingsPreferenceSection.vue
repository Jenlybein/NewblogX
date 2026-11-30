<script setup lang="ts">
import { NButton, NCard, NSwitch } from "naive-ui";
import type { MessagePreference } from "~/types/api";

defineProps<{
  form: MessagePreference;
}>();

const emit = defineEmits<{
  save: [];
  update: [Partial<MessagePreference>];
}>();
</script>

<template>
  <NCard class="studio-list-card" :bordered="false">
    <div class="studio-toolbar">
      <div>
        <div class="eyebrow">Preference</div>
        <h2 class="section-title mt-2">消息偏好</h2>
      </div>
      <NButton type="primary" data-role="settings-save-notify" @click="emit('save')">保存偏好</NButton>
    </div>

    <div class="mt-4">
      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">点赞提醒</span>
          <p class="settings-row__hint">有人给你的文章点赞时收到站内提醒。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.digg_notice_enabled"
            @update:value="(value) => emit('update', { digg_notice_enabled: value })"
          />
        </div>
      </div>

      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">评论提醒</span>
          <p class="settings-row__hint">有新的评论时收到站内提醒。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.comment_notice_enabled"
            @update:value="(value) => emit('update', { comment_notice_enabled: value })"
          />
        </div>
      </div>

      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">收藏提醒</span>
          <p class="settings-row__hint">有人收藏你的文章时收到站内提醒。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.favor_notice_enabled"
            @update:value="(value) => emit('update', { favor_notice_enabled: value })"
          />
        </div>
      </div>

      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">私信提醒</span>
          <p class="settings-row__hint">收到新私信时收到站内提醒。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.private_chat_notice_enabled"
            @update:value="(value) => emit('update', { private_chat_notice_enabled: value })"
          />
        </div>
      </div>
    </div>
  </NCard>
</template>
