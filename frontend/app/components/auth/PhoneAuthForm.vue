<script setup lang="ts">
import { toTypedSchema } from "@vee-validate/zod";
import { useForm } from "vee-validate";
import { z } from "zod";
import { NButton, NForm, NFormItem, NInput, useMessage } from "naive-ui";
import { errorMessage } from "~/utils/errorMessage";
import { PHONE_PATTERN, useVerificationCodeFlow } from "~/composables/useVerificationCodeFlow";
import ImageCaptchaField from "~/components/auth/ImageCaptchaField.vue";

const emit = defineEmits<{
  success: [];
}>();

const authStore = useAuthStore();
const message = useMessage();
const codeFlow = useVerificationCodeFlow({
  channel: "sms",
  purpose: "login",
  captchaScope: "phone_verify",
});

const schema = toTypedSchema(
  z.object({
    phone: z.string().regex(PHONE_PATTERN, "请输入 11 位手机号"),
    code: z.string().min(4, "请输入验证码"),
  }),
);

const { defineField, handleSubmit, errors, values, isSubmitting } = useForm({
  validationSchema: schema,
  initialValues: {
    phone: "",
    code: "",
  },
});

const [phone, phoneProps] = defineField("phone");
const [code, codeProps] = defineField("code");

async function handleSendCode() {
  const result = await codeFlow.send(values.phone ?? "");
  if (result.ok) {
    message.success("验证码已发送");
  } else if (result.reason === "failed") {
    message.error(result.message);
  } else if (result.message) {
    message.warning(result.message);
  }
}

const onSubmit = handleSubmit(async (formValues) => {
  try {
    await authStore.loginByPhone({ phone: formValues.phone, code: formValues.code });
    message.success("登录成功");
    emit("success");
  } catch (error) {
    message.error(errorMessage(error, "登录失败"));
    // 与密码登录一致：失败就换一张图形码，否则过期的那张会一直挂在页面上。
    void codeFlow.captcha.refresh();
  }
});
</script>

<template>
  <NForm @submit.prevent="onSubmit">
    <NFormItem label="手机号" :feedback="errors.phone">
      <!-- 手机号同样走 input-props：NInput 的 type 不认 tel，numeric 键盘靠 inputmode。 -->
      <NInput
        v-model:value="phone"
        v-bind="phoneProps"
        maxlength="11"
        placeholder="输入 11 位手机号"
        :input-props="{
          type: 'tel',
          inputmode: 'tel',
          autocomplete: 'tel',
        }" />
    </NFormItem>
    <NFormItem label="验证码" :feedback="errors.code">
      <div class="flex w-full gap-3">
        <NInput
          v-model:value="code"
          v-bind="codeProps"
          maxlength="8"
          placeholder="输入短信验证码"
          :input-props="{ inputmode: 'numeric', autocomplete: 'one-time-code' }" />
        <NButton
          secondary
          class="min-w-[6.5rem] shrink-0 tabular-nums"
          :loading="codeFlow.sending.value"
          :disabled="codeFlow.sendDisabled.value"
          @click="handleSendCode"
        >
          {{ codeFlow.sendLabel.value }}
        </NButton>
      </div>
    </NFormItem>
    <NFormItem v-if="codeFlow.captcha.enabled.value">
      <ImageCaptchaField
        :image="codeFlow.captcha.image.value"
        :code="codeFlow.captcha.code.value"
        :loading="codeFlow.captcha.loading.value"
        @update:code="value => (codeFlow.captcha.code.value = value)"
        @refresh="codeFlow.captcha.refresh"
      />
    </NFormItem>
    <NButton type="primary" attr-type="submit" block :loading="isSubmitting || authStore.pending">
      登录 / 注册
    </NButton>
    <p class="mt-3 text-center text-xs muted">未注册的手机号验证通过后将自动创建账号</p>
  </NForm>
</template>
