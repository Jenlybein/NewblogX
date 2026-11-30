<script setup lang="ts">
import { reactive, ref } from "vue";
import { NButton, NCard, NInput, NModal, useMessage } from "naive-ui";
import ImageCaptchaField from "~/components/auth/ImageCaptchaField.vue";
import { useVerificationCodeFlow } from "~/composables/useVerificationCodeFlow";
import type { SettingsActionResult } from "~/composables/useAccountSettingsSession";

const props = defineProps<{
  currentEmail: string;
  hasBoundEmail: boolean;
  maskedEmailText: string;
  currentPhone: string;
  hasBoundPhone: boolean;
  maskedPhoneText: string;
  hasBoundPassword: boolean;
  maskedPasswordText: string;
  bindEmailAction: (payload: { email_id: string; email_code: string }) => Promise<SettingsActionResult>;
  bindPhoneAction: (payload: { phone: string; code: string }) => Promise<SettingsActionResult>;
  updatePasswordAction: (payload: {
    old_password: string;
    new_password: string;
    phone: string;
    sms_code: string;
  }) => Promise<SettingsActionResult>;
}>();

const message = useMessage();

const showEmailModal = ref(false);
const showPhoneModal = ref(false);
const showPasswordModal = ref(false);

const emailBindForm = reactive({
  email: "",
  email_code: "",
});

const phoneBindForm = reactive({
  phone: "",
  code: "",
});

const passwordForm = reactive({
  old_password: "",
  new_password: "",
  phone: "",
  sms_code: "",
});

/** 三条发码流各自独立状态（倒计时、图形码、email_id 互不串扰）。 */
const emailBindCodeFlow = useVerificationCodeFlow({
  channel: "email",
  purpose: "bindEmail",
  captchaScope: "email_verify",
});

const phoneBindCodeFlow = useVerificationCodeFlow({
  channel: "sms",
  purpose: "login",
  captchaScope: "phone_verify",
});

const passwordSmsFlow = useVerificationCodeFlow({
  channel: "sms",
  purpose: "passwordProof",
  captchaScope: "phone_verify",
});

function notifyResult(result: SettingsActionResult) {
  if (result.ok) {
    message.success(result.message);
  } else if (result.level === "warning") {
    message.warning(result.message);
  } else {
    message.error(result.message);
  }
}

function openEmailModalDialog() {
  emailBindForm.email = props.currentEmail || emailBindForm.email;
  emailBindForm.email_code = "";
  emailBindCodeFlow.reset({ refreshCaptcha: true });
  showEmailModal.value = true;
}

function openPhoneModal() {
  phoneBindForm.phone = "";
  phoneBindForm.code = "";
  phoneBindCodeFlow.reset({ refreshCaptcha: true });
  showPhoneModal.value = true;
}

function openPasswordModalDialog() {
  passwordForm.old_password = "";
  passwordForm.new_password = "";
  passwordForm.phone = props.currentPhone;
  passwordForm.sms_code = "";
  passwordSmsFlow.reset({ refreshCaptcha: !props.hasBoundPassword });
  showPasswordModal.value = true;
}

async function sendBindCode() {
  const result = await emailBindCodeFlow.send(emailBindForm.email);
  if (result.ok) {
    message.success("邮箱验证码已发送");
  } else if (result.reason === "failed") {
    message.error(result.message);
  } else if (result.message) {
    message.warning(result.message);
  }
}

async function submitBindEmail() {
  const result = await props.bindEmailAction({
    email_id: emailBindCodeFlow.emailId.value,
    email_code: emailBindForm.email_code,
  });
  notifyResult(result);
  if (result.ok) {
    emailBindForm.email_code = "";
    emailBindCodeFlow.reset();
    showEmailModal.value = false;
  }
}

async function sendPhoneBindCode() {
  const result = await phoneBindCodeFlow.send(phoneBindForm.phone);
  if (result.ok) {
    message.success("短信验证码已发送");
  } else if (result.reason === "failed") {
    message.error(result.message);
  } else if (result.message) {
    message.warning(result.message);
  }
}

async function submitBindPhone() {
  const result = await props.bindPhoneAction({
    phone: phoneBindForm.phone,
    code: phoneBindForm.code,
  });
  notifyResult(result);
  if (result.ok) {
    phoneBindForm.code = "";
    phoneBindCodeFlow.reset();
    showPhoneModal.value = false;
  }
}

async function sendPasswordCode() {
  if (!props.hasBoundPhone) {
    message.warning("当前账号还没有绑定手机号，无法用短信验证身份");
    return;
  }
  const result = await passwordSmsFlow.send(props.currentPhone);
  if (result.ok) {
    message.success("验证码已发送");
  } else if (result.reason === "failed") {
    message.error(result.message);
  } else if (result.message) {
    message.warning(result.message);
  }
}

async function submitPasswordReset() {
  const result = await props.updatePasswordAction({ ...passwordForm });
  notifyResult(result);
  if (result.ok) {
    passwordForm.old_password = "";
    passwordForm.sms_code = "";
    passwordForm.new_password = "";
    passwordSmsFlow.reset();
    showPasswordModal.value = false;
  }
}
</script>

<template>
  <div>
    <NCard class="studio-list-card" :bordered="false">
      <div class="eyebrow">Security</div>
      <h2 class="section-title mt-2">账号安全</h2>
      <p class="mt-1 text-sm muted">邮箱与密码都走独立弹窗：改它们要验证码 / 旧密码，不适合塞在行内。</p>

      <div class="mt-4">
        <div class="settings-row">
          <span class="settings-row__label">手机号</span>
          <div class="settings-row__control flex items-center justify-between gap-3">
            <span class="text-sm muted">{{ maskedPhoneText }}</span>
            <!-- 手机号是登录主标识：未绑定时给一个入口，已绑定时只说明用途（换绑本期不做）。 -->
            <NButton
              v-if="!hasBoundPhone"
              text
              type="primary"
              data-role="settings-bind-phone"
              @click="openPhoneModal()"
            >
              绑定手机号
            </NButton>
            <span v-else class="text-xs muted">用于登录与找回</span>
          </div>
        </div>

        <div class="settings-row">
          <span class="settings-row__label">邮箱</span>
          <div class="settings-row__control flex items-center justify-between gap-3">
            <span class="text-sm muted">{{ maskedEmailText }}</span>
            <NButton text type="primary" data-role="settings-bind-email" @click="openEmailModalDialog()">
              {{ hasBoundEmail ? "修改邮箱" : "绑定邮箱" }}
            </NButton>
          </div>
        </div>

        <div class="settings-row">
          <span class="settings-row__label">密码</span>
          <div class="settings-row__control flex items-center justify-between gap-3">
            <span class="text-sm muted">{{ maskedPasswordText }}</span>
            <NButton text type="primary" data-role="settings-bind-password" @click="openPasswordModalDialog()">
              {{ hasBoundPassword ? "修改密码" : "设置密码" }}
            </NButton>
          </div>
        </div>
      </div>

      <!-- 没有危险区：站点没有"注销账号"端点，放一个点了会失败的按钮只是骗人。 -->
    </NCard>

    <NModal
      v-model:show="showEmailModal"
      preset="card"
      title="修改邮箱"
      class="w-[min(92vw,520px)]"
      :mask-closable="false"
    >
      <div class="space-y-4">
        <label class="space-y-2 block">
          <span class="text-sm font-medium">邮箱地址</span>
          <NInput v-model:value="emailBindForm.email" placeholder="name@example.com" />
        </label>
        <div class="flex flex-wrap items-center gap-3">
          <NButton secondary :disabled="emailBindCodeFlow.sendDisabled.value" @click="sendBindCode()">
            {{ emailBindCodeFlow.sendLabel.value }}
          </NButton>
          <span v-if="emailBindCodeFlow.emailId.value" class="glass-badge">email_id 已生成</span>
        </div>
        <ImageCaptchaField
          v-if="emailBindCodeFlow.captcha.enabled.value"
          :image="emailBindCodeFlow.captcha.image.value"
          :code="emailBindCodeFlow.captcha.code.value"
          :loading="emailBindCodeFlow.captcha.loading.value"
          @update:code="value => (emailBindCodeFlow.captcha.code.value = value)"
          @refresh="emailBindCodeFlow.captcha.refresh"
        />
        <label class="space-y-2 block">
          <span class="text-sm font-medium">邮箱验证码</span>
          <NInput v-model:value="emailBindForm.email_code" maxlength="8" placeholder="输入邮箱验证码…" />
        </label>
        <div class="flex justify-end gap-2 pt-1">
          <NButton quaternary @click="showEmailModal = false">取消</NButton>
          <NButton type="primary" @click="submitBindEmail()">{{ hasBoundEmail ? "确认修改" : "确认绑定" }}</NButton>
        </div>
      </div>
    </NModal>

    <NModal
      v-model:show="showPhoneModal"
      preset="card"
      title="绑定手机号"
      class="w-[min(92vw,520px)]"
      :mask-closable="false"
    >
      <div class="space-y-4">
        <label class="space-y-2 block">
          <span class="text-sm font-medium">手机号</span>
          <NInput v-model:value="phoneBindForm.phone" maxlength="11" placeholder="11 位手机号" />
        </label>
        <div class="flex flex-wrap items-center gap-3">
          <NButton secondary :disabled="phoneBindCodeFlow.sendDisabled.value" @click="sendPhoneBindCode()">
            {{ phoneBindCodeFlow.sendLabel.value }}
          </NButton>
          <span class="text-xs muted">验证码发到上面这个号码，用来确认它确实在你手上</span>
        </div>
        <ImageCaptchaField
          v-if="phoneBindCodeFlow.captcha.enabled.value"
          :image="phoneBindCodeFlow.captcha.image.value"
          :code="phoneBindCodeFlow.captcha.code.value"
          :loading="phoneBindCodeFlow.captcha.loading.value"
          @update:code="value => (phoneBindCodeFlow.captcha.code.value = value)"
          @refresh="phoneBindCodeFlow.captcha.refresh"
        />
        <label class="space-y-2 block">
          <span class="text-sm font-medium">短信验证码</span>
          <NInput v-model:value="phoneBindForm.code" maxlength="6" placeholder="6 位数字" />
        </label>
        <div class="flex justify-end gap-2 pt-1">
          <NButton quaternary @click="showPhoneModal = false">取消</NButton>
          <NButton type="primary" @click="submitBindPhone()">确认绑定</NButton>
        </div>
      </div>
    </NModal>

    <NModal
      v-model:show="showPasswordModal"
      preset="card"
      :title="hasBoundPassword ? '修改密码' : '设置密码'"
      class="w-[min(92vw,520px)]"
      :mask-closable="false"
    >
      <div class="space-y-4">
        <p v-if="hasBoundPassword" class="text-sm leading-6 muted">修改密码需要先提交旧密码和新密码。</p>
        <p v-else class="text-sm leading-6 muted">
          手机号注册的账号还没有密码。设置后即可用「用户名 + 密码」登录；为防止会话被盗后被人锁死账号，这里要用绑定手机号的短信验证码确认是本人。
        </p>

        <template v-if="hasBoundPassword">
          <label class="space-y-2 block">
            <span class="text-sm font-medium">旧密码</span>
            <NInput v-model:value="passwordForm.old_password" type="password" show-password-on="click" />
          </label>
        </template>

        <template v-else>
          <label class="space-y-2 block">
            <span class="text-sm font-medium">手机号</span>
            <NInput v-model:value="passwordForm.phone" readonly placeholder="当前账号绑定的手机号" />
          </label>
          <label class="space-y-2 block">
            <span class="text-sm font-medium">短信验证码</span>
            <div class="flex gap-2">
              <NInput v-model:value="passwordForm.sms_code" maxlength="8" placeholder="输入短信验证码" />
              <NButton
                secondary
                :disabled="passwordSmsFlow.sendDisabled.value || !hasBoundPhone"
                @click="sendPasswordCode()"
              >
                {{ passwordSmsFlow.sendLabel.value }}
              </NButton>
            </div>
          </label>
          <ImageCaptchaField
            v-if="passwordSmsFlow.captcha.enabled.value"
            :image="passwordSmsFlow.captcha.image.value"
            :code="passwordSmsFlow.captcha.code.value"
            :loading="passwordSmsFlow.captcha.loading.value"
            @update:code="value => (passwordSmsFlow.captcha.code.value = value)"
            @refresh="passwordSmsFlow.captcha.refresh"
          />
          <p v-if="!hasBoundPhone" class="text-xs muted">当前账号没有绑定手机号，暂时无法设置密码。</p>
        </template>

        <label class="space-y-2 block">
          <span class="text-sm font-medium">新密码</span>
          <NInput v-model:value="passwordForm.new_password" type="password" show-password-on="click" />
        </label>
        <div class="flex justify-end gap-2 pt-1">
          <NButton quaternary @click="showPasswordModal = false">取消</NButton>
          <NButton type="primary" @click="submitPasswordReset()">{{ hasBoundPassword ? "确认修改" : "确认设置" }}</NButton>
        </div>
      </div>
    </NModal>
  </div>
</template>
