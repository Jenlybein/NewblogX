<script setup lang="ts">
import { computed } from "vue";
import { NCard, useMessage } from "naive-ui";
import ModerationRecordPanel from "~/components/studio/ModerationRecordPanel.vue";
import SettingsPreferenceSection from "~/components/studio/SettingsPreferenceSection.vue";
import SettingsPrivacySection from "~/components/studio/SettingsPrivacySection.vue";
import SettingsProfileSection from "~/components/studio/SettingsProfileSection.vue";
import SettingsSecuritySection from "~/components/studio/SettingsSecuritySection.vue";
import SettingsVisibilitySection from "~/components/studio/SettingsVisibilitySection.vue";
import {
  useAccountSettingsSession,
  type SettingsActionResult,
} from "~/composables/useAccountSettingsSession";
import {
  SETTINGS_SECTION_TABS,
  resolveSettingsSection,
} from "~/utils/studioSettings";

definePageMeta({
  layout: "studio",
  middleware: "auth",
});

const message = useMessage();
const route = useRoute();
const session = useAccountSettingsSession();

/** 当前分栏：不认识的 section 一律回落到「个人资料」，不显示空白页。 */
const activeSection = computed(() => resolveSettingsSection(route.query.section));

/** 并行拉取资料 / 消息偏好 / 标签选项（ADR-0016 约束 22：不串行阻塞）。 */
await useAsyncData("studio-settings-initial", () => session.loadInitial());

function notifyResult(result: SettingsActionResult) {
  if (result.ok) {
    message.success(result.message);
  } else if (result.level === "warning") {
    message.warning(result.message);
  } else {
    message.error(result.message);
  }
}

async function handleSaveProfile() {
  notifyResult(await session.saveProfile());
}

async function handleSavePreference() {
  notifyResult(await session.savePreference());
}

async function handleSaveVisibility() {
  notifyResult(await session.saveVisibility());
}

async function handleSavePrivacy() {
  notifyResult(await session.savePrivacy());
}

useSeoMeta({
  title: "个人中心 - 账号设置",
});
useNoIndexPage();
</script>

<template>
  <div class="page-stack">
    <!-- 单列 + 分栏（票 355）：一屏只看一个分栏，切换靠侧栏子项与页内 tab。 -->
    <nav class="settings-tabs" aria-label="账号设置分栏">
      <NuxtLink
        v-for="tab in SETTINGS_SECTION_TABS"
        :key="tab.key"
        :to="`/studio/settings?section=${tab.key}`"
        class="settings-tabs__tab"
        :class="{ 'is-active': activeSection === tab.key }"
        :data-role="`settings-tab-${tab.key}`"
      >
        {{ tab.label }}
      </NuxtLink>
    </nav>

    <SettingsProfileSection
      v-if="activeSection === 'profile'"
      :form="session.profileForm"
      :tag-options="session.tagOptions.value"
      :mute-notice-text="session.muteNoticeText.value"
      @update="(patch) => Object.assign(session.profileForm, patch)"
      @avatar-dirty="(dirty) => (session.avatarDirty.value = dirty)"
      @save="handleSaveProfile"
    />

    <SettingsSecuritySection
      v-else-if="activeSection === 'security'"
      :current-email="session.currentEmail.value"
      :has-bound-email="session.hasBoundEmail.value"
      :masked-email-text="session.maskedEmailText.value"
      :current-phone="session.currentPhone.value"
      :has-bound-phone="session.hasBoundPhone.value"
      :masked-phone-text="session.maskedPhoneText.value"
      :has-bound-password="session.hasBoundPassword.value"
      :masked-password-text="session.maskedPasswordText.value"
      :bind-email-action="session.bindEmail"
      :bind-phone-action="session.bindUserPhone"
      :update-password-action="session.updatePassword"
    />

    <SettingsPreferenceSection
      v-else-if="activeSection === 'notify'"
      :form="session.preferenceForm"
      @update="(patch) => Object.assign(session.preferenceForm, patch)"
      @save="handleSavePreference"
    />

    <SettingsVisibilitySection
      v-else-if="activeSection === 'visibility'"
      :form="session.profileForm"
      @update="(patch) => Object.assign(session.profileForm, patch)"
      @save="handleSaveVisibility"
    />

    <SettingsPrivacySection
      v-else-if="activeSection === 'privacy'"
      :form="session.profileForm"
      @update="(patch) => Object.assign(session.profileForm, patch)"
      @save="handleSavePrivacy"
    />

    <NCard v-else-if="activeSection === 'moderation'" class="studio-list-card" :bordered="false">
      <div class="studio-toolbar">
        <div>
          <div class="eyebrow">Moderation</div>
          <h2 class="section-title mt-2">违规记录</h2>
        </div>
      </div>
      <div class="mt-4">
        <!-- 分数与申诉放在同一屏：看到分数的人紧接着就想申诉，
             中间隔一次跳转会让「7 天窗口」白白过期。 -->
        <ModerationRecordPanel />
      </div>
    </NCard>
  </div>
</template>
