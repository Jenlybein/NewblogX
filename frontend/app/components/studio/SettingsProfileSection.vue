<script setup lang="ts">
import { computed, reactive, ref } from "vue";
import { NAlert, NButton, NCard, NInput, useMessage } from "naive-ui";
import AppAvatar from "~/components/common/AppAvatar.vue";
import ChipSelect from "~/components/common/ChipSelect.vue";
import ImageCropDialog from "~/components/studio/ImageCropDialog.vue";
import { uploadImageByTask } from "~/services/image";
import { useImageCropUpload } from "~/composables/useImageCropUpload";
import type { OptionItem } from "~/types/api";
import {
  AVATAR_RATIO_TEXT,
  AVATAR_SHAPE_OPTIONS,
  AVATAR_SHAPE_TARGET,
  resolveAvatarInitial,
  resolveAvatarUrl,
  shapeAvatar,
  shapeAvatarWithFraming,
} from "~/utils/avatar";
import { errorMessage } from "~/utils/errorMessage";
import { isImageFile, measureImage, type ShapeFramingState } from "~/utils/imageShaping";

export interface ProfileSectionForm {
  username: string;
  nickname: string;
  avatar: string;
  avatar_image_id: string | null;
  abstract: string;
  like_tag_ids: string[];
}

const props = defineProps<{
  form: ProfileSectionForm;
  tagOptions: OptionItem[];
  muteNoticeText: string;
}>();

const emit = defineEmits<{
  save: [];
  update: [Partial<ProfileSectionForm>];
  "avatar-dirty": [boolean];
}>();

const message = useMessage();
const avatarFileInputRef = ref<HTMLInputElement | null>(null);

/**
 * 头像的上传顺序与封面同源（`useImageCropUpload`）：
 * 合规 1:1 → 居中定形 256×256 PNG 直接上传；不合规 → 只打开裁剪窗。
 */
const avatarCropFlow = useImageCropUpload({
  options: AVATAR_SHAPE_OPTIONS,
  timeoutMessage: "头像处理超时，请换一张图重试",
  stageLabels: { uploading_to_qiniu: "正在上传头像…" },
  messages: {
    checking: "正在检查图片比例…",
    framingRequired: `图片比例不符合 ${AVATAR_RATIO_TEXT}，请选择要露出的区域`,
    shapingConfirm: "正在按选定区域定形头像…",
    cancelled: "已取消本次上传，保留原头像",
  },
  measure: (file) => measureImage(file),
  shape: async (file, options) => {
    const blob = options.framing
      ? await shapeAvatarWithFraming(file, options.framing)
      : await shapeAvatar(file);
    return {
      file: new File([blob], "avatar.png", { type: blob.type }),
      previewUrl: "",
      size: AVATAR_SHAPE_OPTIONS.target,
    };
  },
  requestFraming: () => {
    // 裁剪状态与预览 URL 已由 useImageCropUpload 接管。
  },
  upload: (shaped, onStage) =>
    uploadImageByTask(shaped.file, {
      onStage,
      purpose: "avatar",
    }),
  onReady: (uploadResult) => {
    emit("update", { avatar: uploadResult.url, avatar_image_id: uploadResult.imageId });
    emit("avatar-dirty", true);
    avatarUploading.stage = "头像上传完成";
    message.success("头像上传成功");
  },
  onPendingAudit: (outcome) => {
    message.info(outcome.message);
  },
  onRejected: (outcome) => {
    message.warning(outcome.message);
  },
  onError: (error) => {
    message.error(errorMessage(error, "头像上传失败"));
  },
});

const { cropRequest: avatarCropRequest, cropPreviewUrl: avatarCropPreviewUrl } = avatarCropFlow;
const avatarUploading = reactive({
  pending: avatarCropFlow.uploading,
  stage: avatarCropFlow.stage,
});

const profileAvatarPreview = computed(() => resolveAvatarUrl(props.form.avatar));
const profileAvatarInitial = computed(() =>
  resolveAvatarInitial(props.form.nickname || props.form.username, "我"),
);

function handleSaveClick() {
  if (avatarUploading.pending) {
    message.warning("头像仍在上传中，请稍后再保存资料。");
    return;
  }
  emit("save");
}

function openAvatarPicker() {
  if (avatarUploading.pending) {
    return;
  }
  avatarFileInputRef.value?.click();
}

function clearAvatar() {
  emit("update", { avatar: "", avatar_image_id: null });
  emit("avatar-dirty", true);
  avatarUploading.stage = "";
  if (avatarFileInputRef.value) {
    avatarFileInputRef.value.value = "";
  }
}

async function handleAvatarFileChange(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file) {
    return;
  }

  if (!isImageFile(file)) {
    message.warning("请选择图片文件作为头像");
    input.value = "";
    return;
  }

  try {
    await avatarCropFlow.select(file);
  } finally {
    input.value = "";
  }
}

/** 裁剪窗确认：按选定区域定形成新的 256×256 PNG 再上传（不存裁剪参数）。 */
async function confirmAvatarCrop(framing: ShapeFramingState) {
  try {
    await avatarCropFlow.confirm(framing);
  } finally {
    if (avatarFileInputRef.value) {
      avatarFileInputRef.value.value = "";
    }
  }
}

/** 裁剪窗取消：中止本次上传；原头像保持不变。 */
function cancelAvatarCrop() {
  avatarCropFlow.cancel();
}
</script>

<template>
  <div data-agent-ignore="true">
    <NCard class="studio-list-card" :bordered="false">
      <div class="studio-toolbar">
        <div>
          <div class="eyebrow">Profile</div>
          <h2 class="section-title mt-2">个人资料</h2>
        </div>
        <NButton
          type="primary"
          :disabled="avatarUploading.pending"
          data-role="settings-save-profile"
          @click="handleSaveClick()"
        >
          保存资料
        </NButton>
      </div>

      <!-- 禁言状态（票 399）：到期自动恢复，不需要找管理员。 -->
      <NAlert
        v-if="muteNoticeText"
        type="warning"
        class="mt-4"
        data-role="settings-mute-banner"
      >
        {{ muteNoticeText }}
      </NAlert>

      <div class="mt-4">
        <div class="settings-row">
          <span class="settings-row__label">用户名</span>
          <div class="settings-row__control">
            <NInput
              :value="form.username"
              maxlength="20"
              placeholder="输入用户名…"
              @update:value="(value) => emit('update', { username: value })"
            />
          </div>
        </div>

        <div class="settings-row">
          <span class="settings-row__label">昵称</span>
          <div class="settings-row__control">
            <NInput
              :value="form.nickname"
              maxlength="20"
              placeholder="输入昵称…"
              @update:value="(value) => emit('update', { nickname: value })"
            />
          </div>
        </div>

        <div class="settings-row settings-row--switch">
          <span class="settings-row__label">头像</span>
          <div class="settings-row__control">
            <input
              ref="avatarFileInputRef"
              type="file"
              accept="image/*"
              class="hidden"
              @change="handleAvatarFileChange"
            >

            <div class="flex min-h-[72px] flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
              <div class="flex items-center gap-3">
                <AppAvatar
                  :size="56"
                  :src="profileAvatarPreview"
                  :name="profileAvatarInitial"
                  :fallback="profileAvatarInitial"
                />
                <div class="space-y-1">
                  <p class="text-sm font-medium">更新你的个人头像</p>
                  <p class="text-xs muted">支持 JPG / PNG / WebP，会上传前居中裁成方形并压到 256×256</p>
                </div>
              </div>

              <div class="flex flex-wrap gap-2 sm:justify-end">
                <NButton quaternary :loading="avatarUploading.pending" @click="openAvatarPicker()">
                  {{ form.avatar ? "重新上传头像" : "选择头像图片" }}
                </NButton>
                <NButton v-if="form.avatar || form.avatar_image_id" quaternary @click="clearAvatar()">
                  移除头像
                </NButton>
              </div>
            </div>

            <p v-if="avatarUploading.stage" class="mt-3 text-xs muted">{{ avatarUploading.stage }}</p>
          </div>
        </div>

        <div class="settings-row settings-row--switch">
          <span class="settings-row__label">个人简介</span>
          <div class="settings-row__control">
            <NInput
              :value="form.abstract"
              type="textarea"
              :autosize="{ minRows: 3, maxRows: 6 }"
              maxlength="120"
              placeholder="介绍你的创作方向、关注主题或个人偏好…"
              @update:value="(value) => emit('update', { abstract: value })"
            />
          </div>
        </div>

        <div class="settings-row settings-row--switch">
          <span class="settings-row__label">偏好标签</span>
          <div class="settings-row__control">
            <ChipSelect
              :model-value="form.like_tag_ids"
              multiple
              :max-tag-count="5"
              :options="tagOptions"
              placeholder="选择你感兴趣的标签，提交时会走 like_tag_ids"
              data-role="settings-like-tags"
              @update:model-value="(value) => emit('update', { like_tag_ids: Array.isArray(value) ? value : [] })"
            />
            <p class="settings-row__hint">读者侧会用这些标签给你推荐相关内容。</p>
          </div>
        </div>
      </div>
    </NCard>

    <ImageCropDialog
      :show="avatarCropRequest !== null"
      :src="avatarCropPreviewUrl"
      :image-width="avatarCropRequest?.width ?? 0"
      :image-height="avatarCropRequest?.height ?? 0"
      :target="AVATAR_SHAPE_TARGET"
      :ratio-text="AVATAR_RATIO_TEXT"
      title="裁剪头像（固定 1:1）"
      @confirm="confirmAvatarCrop"
      @cancel="cancelAvatarCrop"
    />
  </div>
</template>
