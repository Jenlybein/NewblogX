<script setup lang="ts">
import { computed, onBeforeUnmount } from "vue";
import type { ComponentPublicInstance } from "vue";

import { BRAND } from "~/utils/brand";

const props = withDefaults(
  defineProps<{
    size?: "sm" | "md" | "lg" | "xl";
    tone?: "default" | "invert";
    layout?: "inline" | "stack";
    interactive?: boolean;
  }>(),
  { size: "md", tone: "default", layout: "inline", interactive: false },
);

const SIZE_CLASSES = {
  sm: { primary: "text-base", secondary: "text-[10px]" },
  md: { primary: "text-xl", secondary: "text-xs" },
  lg: { primary: "text-2xl", secondary: "text-sm" },
  xl: { primary: "text-4xl", secondary: "text-base" },
} as const;

const layoutClass = computed(() =>
  props.layout === "stack" ? "flex-col items-start gap-0.5" : "items-baseline gap-2",
);
// 字标取 display 族（#21 字体分工：字标 / 大标题是 Sora，正文与 UI 是 Inter）。
// 倒色字标只用于深墨面（页脚 / 封面），字色走语义层的反白 token。
const primaryClass = computed(() => [
  SIZE_CLASSES[props.size].primary,
  "font-display leading-none tracking-title-lg",
  props.tone === "invert" ? "text-inverse" : "text-ink",
]);
const secondaryClass = computed(() => [
  SIZE_CLASSES[props.size].secondary,
  "font-cjk font-semibold leading-none",
  props.tone === "invert" ? "text-inverse opacity-80" : "text-ink-muted",
]);

const primaryChars = Array.from(BRAND.wordmark.primary);

// 仅在 interactive=true（顶栏左侧英文标题）时驱动单字果冻弹动；
// 静止后自动停帧（零空闲 CPU），并在 prefers-reduced-motion 下完全不启动。
const SPRING_K = 0.16;
const VELOCITY_DECAY = 0.78;
const REST_EPSILON = 0.001;
const IMPULSE = {
  hover: { vx: 0.22, vy: -0.26 },
  press: { vx: 0.34, vy: -0.38 },
} as const;

interface CharSpringState {
  sx: number;
  sy: number;
  vx: number;
  vy: number;
}

const charStates: CharSpringState[] = primaryChars.map(() => ({
  sx: 1,
  sy: 1,
  vx: 0,
  vy: 0,
}));
const charElements: Array<HTMLElement | null> = primaryChars.map(() => null);
let rafId: number | null = null;

function setCharRef(el: Element | ComponentPublicInstance | null, index: number) {
  charElements[index] = el instanceof HTMLElement ? el : null;
}

function isReducedMotion(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  try {
    return Boolean(window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  } catch {
    return false;
  }
}

function resetAllChars() {
  for (let index = 0; index < charStates.length; index += 1) {
    const state = charStates[index]!;
    state.sx = 1;
    state.sy = 1;
    state.vx = 0;
    state.vy = 0;
    const el = charElements[index];
    if (el) el.style.transform = "";
  }
}

function stopLoop() {
  if (rafId !== null && typeof cancelAnimationFrame === "function") {
    cancelAnimationFrame(rafId);
  }
  rafId = null;
}

function tick() {
  rafId = null;
  if (!props.interactive || isReducedMotion()) {
    resetAllChars();
    return;
  }

  let hasMoving = false;
  for (let index = 0; index < charStates.length; index += 1) {
    const state = charStates[index]!;
    const el = charElements[index];
    state.vx += (1 - state.sx) * SPRING_K;
    state.vy += (1 - state.sy) * SPRING_K;
    state.vx *= VELOCITY_DECAY;
    state.vy *= VELOCITY_DECAY;
    state.sx += state.vx;
    state.sy += state.vy;

    const settled =
      Math.abs(1 - state.sx) < REST_EPSILON &&
      Math.abs(state.vx) < REST_EPSILON &&
      Math.abs(1 - state.sy) < REST_EPSILON &&
      Math.abs(state.vy) < REST_EPSILON;

    if (settled) {
      state.sx = 1;
      state.sy = 1;
      state.vx = 0;
      state.vy = 0;
      if (el) el.style.transform = "";
    } else {
      hasMoving = true;
      if (el) {
        el.style.transform = `scale(${state.sx.toFixed(3)}, ${state.sy.toFixed(3)})`;
      }
    }
  }

  if (hasMoving && typeof requestAnimationFrame === "function") {
    rafId = requestAnimationFrame(tick);
  }
}

function impulseChar(index: number, kind: keyof typeof IMPULSE) {
  if (!props.interactive || isReducedMotion()) return;
  const state = charStates[index];
  if (!state) return;
  const delta = IMPULSE[kind];
  state.vx += delta.vx;
  state.vy += delta.vy;
  if (rafId === null && typeof requestAnimationFrame === "function") {
    rafId = requestAnimationFrame(tick);
  }
}

onBeforeUnmount(() => {
  stopLoop();
});
</script>

<template>
  <span class="brand-wordmark inline-flex" :class="layoutClass">
    <span
      v-if="interactive"
      :class="[primaryClass, 'brand-wordmark__primary--interactive']"
      :aria-label="BRAND.wordmark.primary"
    >
      <span
        v-for="(ch, index) in primaryChars"
        :key="index"
        :ref="(el) => setCharRef(el, index)"
        class="wordmark-char"
        aria-hidden="true"
        @pointerenter="impulseChar(index, 'hover')"
        @pointerdown="impulseChar(index, 'press')"
      >{{ ch }}</span>
    </span>
    <span v-else :class="primaryClass">{{ BRAND.wordmark.primary }}</span>
    <span :class="secondaryClass">{{ BRAND.wordmark.secondary }}</span>
  </span>
</template>

<style scoped>
.brand-wordmark__primary--interactive {
  display: inline-flex;
}

.wordmark-char {
  display: inline-block;
  transform-origin: center bottom;
}
</style>
