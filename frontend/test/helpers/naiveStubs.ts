import { defineComponent, h } from "vue";

export type StubMap = Record<string, unknown>;

export interface NaiveStubOptions {
  message?: unknown;
  dialog?: unknown;
  modalMode?: "if" | "show";
  modalTestId?: string;
  cardTestId?: string;
  inputTag?: "auto" | "input" | "textarea";
  inputType?: string;
  inputForwardProps?: boolean;
  switchRole?: string;
  emitButtonClick?: boolean;
  dropdownRenderOptions?: boolean;
  overrides?: StubMap;
}

export function createNaiveStubs(options: NaiveStubOptions = {}): StubMap {
  const { message, dialog, modalMode = "if", modalTestId, cardTestId, overrides = {} } = options;

  return {
    NAlert: defineComponent({
      name: "NAlert",
      setup: (_, { slots }) => () =>
        h("div", { "data-test": "alert" }, [h("header", {}, slots.header?.()), slots.default?.()]),
    }),
    NButton: defineComponent({
      name: "NButton",
      props: {
        disabled: { type: Boolean, default: false },
        loading: { type: Boolean, default: false },
        quaternary: { type: Boolean, default: false },
        tertiary: { type: Boolean, default: false },
        type: { type: String, default: undefined },
        size: { type: String, default: "" },
      },
      emits: options.emitButtonClick ? ["click"] : [],
      setup: (props, { slots, emit, attrs }) => () =>
        h(
          "button",
          {
            type: "button",
            ...attrs,
            disabled: props.disabled || undefined,
            ...(props.size ? { "data-size": props.size } : {}),
            ...(options.emitButtonClick ? { onClick: () => emit("click") } : {}),
          },
          slots.default?.(),
        ),
    }),
    NCard: defineComponent({
      name: "NCard",
      setup: (_, { slots }) => () =>
        h("section", cardTestId ? { "data-test": cardTestId } : {}, [slots.default?.(), slots.footer?.()]),
    }),
    NDropdown: defineComponent({
      name: "NDropdown",
      props: { options: { type: Array, default: () => [] } },
      emits: ["select"],
      setup: (props, { slots, emit }) => () =>
        h("div", { class: "dropdown-stub" }, [
          slots.default?.(),
          ...(options.dropdownRenderOptions
            ? [
                h(
                  "div",
                  { class: "dropdown-stub__options" },
                  (props.options as Array<{ key: string; label: string }>).map((opt) =>
                    h(
                      "button",
                      { class: "dropdown-stub__option", "data-key": opt.key, onClick: () => emit("select", opt.key) },
                      opt.label,
                    ),
                  ),
                ),
              ]
            : []),
        ]),
    }),
    NEmpty: defineComponent({ name: "NEmpty", setup: () => () => h("div") }),
    NForm: defineComponent({ name: "NForm", setup: (_, { slots }) => () => h("form", slots.default?.()) }),
    NFormItem: defineComponent({
      name: "NFormItem",
      props: { label: { type: String, default: "" } },
      setup: (props, { slots }) => () => h("div", { "data-label": props.label }, slots.default?.()),
    }),
    NInput: defineComponent({
      name: "NInput",
      inheritAttrs: !options.inputForwardProps,
      props: {
        value: { type: String, default: "" },
        type: { type: String, default: "text" },
        placeholder: { type: String, default: "" },
        disabled: { type: Boolean, default: false },
        inputProps: { type: Object, default: () => ({}) },
      },
      emits: ["update:value", "keyup"],
      setup: (props, { attrs, emit }) => () => {
        const tag =
          options.inputTag === "textarea"
            ? "textarea"
            : options.inputTag === "input"
              ? "input"
              : props.type === "textarea"
                ? "textarea"
                : "input";
        const ip = props.inputProps as { type?: string };
        const nativeType = options.inputType ?? (options.inputForwardProps ? (ip.type ?? props.type) : undefined);
        return h(tag, {
          ...(options.inputForwardProps ? { ...attrs, ...props.inputProps } : {}),
          ...(tag === "input" && nativeType ? { type: nativeType } : {}),
          value: props.value,
          placeholder: props.placeholder,
          disabled: props.disabled || undefined,
          onInput: (e: Event) => emit("update:value", (e.target as HTMLInputElement | HTMLTextAreaElement).value),
          onKeyup: (e: KeyboardEvent) => emit("keyup", e),
        });
      },
    }),
    NModal: defineComponent({
      name: "NModal",
      props: { show: { type: Boolean, default: false } },
      emits: ["update:show"],
      setup: (props, { slots }) => () => {
        if (modalMode === "show") {
          return h("div", { "data-show": String(props.show) }, [slots.header?.(), slots.default?.(), slots.footer?.()]);
        }
        return props.show ? h("div", modalTestId ? { "data-test": modalTestId } : {}, slots.default?.()) : null;
      },
    }),
    NPopover: defineComponent({
      name: "NPopover",
      setup: (_, { slots }) => () => h("div", { "data-test": "popover" }, [slots.trigger?.(), slots.default?.()]),
    }),
    NSelect: defineComponent({
      name: "NSelect",
      props: { value: { type: [String, Array], default: null }, options: { type: Array, default: () => [] } },
      emits: ["update:value"],
      setup: (props) => () => h("div", { "data-test": "select", "data-value": String(props.value ?? "") }),
    }),
    NSkeleton: defineComponent({ name: "NSkeleton", setup: () => () => h("div", { class: "n-skeleton" }) }),
    NSwitch: defineComponent({
      name: "NSwitch",
      inheritAttrs: !options.switchRole,
      props: { value: { type: Boolean, default: false } },
      emits: ["update:value"],
      setup: (_, { attrs }) => () =>
        h("div", options.switchRole ? { ...attrs, role: options.switchRole } : { "data-test": "switch" }),
    }),
    NTabPane: defineComponent({
      name: "NTabPane",
      props: { name: { type: String, required: true } },
      setup: (props, { slots }) => () => h("div", { "data-tab-name": props.name }, slots.default?.()),
    }),
    NTabs: defineComponent({
      name: "NTabs",
      emits: ["update:value"],
      setup: (_, { slots }) => () => h("div", { "data-test": "auth-tabs" }, slots.default?.()),
    }),
    NTag: defineComponent({
      name: "NTag",
      setup: (_, { slots }) => () => h("span", { "data-test": "tag" }, slots.default?.()),
    }),
    ...(message ? { useMessage: () => message } : {}),
    ...(dialog ? { useDialog: () => dialog } : {}),
    ...overrides,
  };
}
