<script setup lang="ts">
import { NButton, NCard, NSwitch } from "naive-ui";

export interface PrivacySectionForm {
  stranger_msg_enabled: boolean;
}

defineProps<{
  form: PrivacySectionForm;
}>();

const emit = defineEmits<{
  save: [];
  update: [Partial<PrivacySectionForm>];
}>();
</script>

<template>
  <NCard class="studio-list-card" :bordered="false">
    <div class="studio-toolbar">
      <div>
        <div class="eyebrow">Privacy</div>
        <h2 class="section-title mt-2">隐私</h2>
      </div>
      <NButton type="primary" data-role="settings-save-privacy" @click="emit('save')">保存隐私设置</NButton>
    </div>

    <div class="mt-4">
      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">允许陌生人给我发私信</span>
          <p class="settings-row__hint">
            关掉后，未关注你、也没有会话往来的人将无法给你发私信；站点总开关仍然生效。
          </p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.stranger_msg_enabled"
            @update:value="(value) => emit('update', { stranger_msg_enabled: value })"
          />
        </div>
      </div>
    </div>
  </NCard>
</template>
