<script setup lang="ts">
import { NButton, NCard, NSwitch } from "naive-ui";

export interface VisibilitySectionForm {
  favorites_visibility: boolean;
  followers_visibility: boolean;
  fans_visibility: boolean;
}

defineProps<{
  form: VisibilitySectionForm;
}>();

const emit = defineEmits<{
  save: [];
  update: [Partial<VisibilitySectionForm>];
}>();
</script>

<template>
  <NCard class="studio-list-card" :bordered="false">
    <div class="studio-toolbar">
      <div>
        <div class="eyebrow">Visibility</div>
        <h2 class="section-title mt-2">可见性</h2>
      </div>
      <NButton type="primary" data-role="settings-save-visibility" @click="emit('save')">保存可见性</NButton>
    </div>

    <div class="mt-4">
      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">收藏夹可见</span>
          <p class="settings-row__hint">关掉后，别人在你的主页看不到收藏夹。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.favorites_visibility"
            @update:value="(value) => emit('update', { favorites_visibility: value })"
          />
        </div>
      </div>

      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">关注列表可见</span>
          <p class="settings-row__hint">关掉后，别人看不到你关注了谁。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.followers_visibility"
            @update:value="(value) => emit('update', { followers_visibility: value })"
          />
        </div>
      </div>

      <div class="settings-row settings-row--switch">
        <div>
          <span class="settings-row__label">粉丝列表可见</span>
          <p class="settings-row__hint">关掉后，别人看不到谁关注了你。</p>
        </div>
        <div class="settings-row__control flex justify-end">
          <NSwitch
            :value="form.fans_visibility"
            @update:value="(value) => emit('update', { fans_visibility: value })"
          />
        </div>
      </div>
    </div>
  </NCard>
</template>
