import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import ImageCaptchaField from "~/components/auth/ImageCaptchaField.vue";

describe("ImageCaptchaField", () => {
  it("图形验证码行撑满表单全宽并与输入框灵活分配宽度", () => {
    const wrapper = mount(ImageCaptchaField, {
      props: {
        image: "data:image/png;base64,abc",
        code: "",
        loading: false,
      },
    });

    const row = wrapper.element as HTMLElement;
    expect(row.classList.contains("w-full")).toBe(true);

    const input = wrapper.get('[data-role="captcha-input"]');
    expect(input.classes()).toContain("flex-1");
    expect(input.classes()).toContain("min-w-0");
  });

  it("点击图片触发刷新，输入验证码向上同步", async () => {
    const wrapper = mount(ImageCaptchaField, {
      props: {
        image: "data:image/png;base64,abc",
        code: "",
        loading: false,
      },
    });

    await wrapper.get('[data-role="captcha-image"]').trigger("click");
    expect(wrapper.emitted("refresh")).toHaveLength(1);

    await wrapper.get('[data-role="captcha-input"] input').setValue("7k9p");
    expect(wrapper.emitted("update:code")).toEqual([["7k9p"]]);
  });
});
