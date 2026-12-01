<script setup lang="ts">
import { toTypedSchema } from "@vee-validate/zod";
import { useForm } from "vee-validate";
import { z } from "zod";
import { NButton, NForm, NFormItem, NInput, useMessage } from "naive-ui";
import { errorMessage } from "~/utils/errorMessage";
import { useVerificationCodeFlow } from "~/composables/useVerificationCodeFlow";
import ImageCaptchaField from "~/components/auth/ImageCaptchaField.vue";

const emit = defineEmits<{
  success: [];
}>();

const authStore = useAuthStore();
const message = useMessage();
const codeFlow = useVerificationCodeFlow({
  channel: "email",
  purpose: "login",
  captchaScope: "email_verify",
});

const schema = toTypedSchema(
  z.object({
    email: z.string().email("请输入有效邮箱"),
    email_code: z.string().min(4, "请输入验证码"),
  }),
);

const { defineField, handleSubmit, errors, values, isSubmitting } = useForm({
  validationSchema: schema,
  initialValues: {
    email: "",
    email_code: "",
  },
});

const [email, emailProps] = defineField("email");
const [emailCode, emailCodeProps] = defineField("email_code");

async function handleSendCode() {
  const result = await codeFlow.send(values.email ?? "");
  if (result.ok) {
    message.success("验证码已发送");
  } else if (result.reason === "failed") {
    message.error(result.message);
  } else if (result.message) {
    message.warning(result.message);
  }
}

const onSubmit = handleSubmit(async (formValues) => {
  if (!codeFlow.emailId.value) {
    message.warning("请先发送验证码");
    return;
  }

  try {
    await authStore.loginByEmailCode({
      email_id: codeFlow.emailId.value,
      email_code: formValues.email_code,
    });
    message.success("登录成功");
    emit("success");
  } catch (error) {
    message.error(errorMessage(error, "登录失败"));
  }
});
</script>

<template>
  <NForm @submit.prevent="onSubmit">
    <NFormItem label="邮箱" :feedback="errors.email">
      <!-- Naive 的 NInput `type` 只认 text/textarea/password：email/tel 必须走 input-props
           落到内部原生输入上，否则类型检查（以及组件库的 type 分支）都不认。 -->
      <NInput
        v-model:value="email"
        v-bind="emailProps"
        placeholder="输入邮箱"
        :input-props="{
          type: 'email',
          autocomplete: 'email',
          spellcheck: 'false',
        }" />
    </NFormItem>
    <NFormItem label="验证码" :feedback="errors.email_code">
      <div class="flex w-full gap-3">
        <NInput
          v-model:value="emailCode"
          v-bind="emailCodeProps"
          placeholder="输入邮箱验证码"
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
      邮箱登录
    </NButton>
  </NForm>
</template>
