<script setup lang="ts">
import type { StudioAiAction } from "~/composables/useStudioAiSelection";
import { usePointerSpecular } from "~/composables/usePointerSpecular";

// 悬浮控件是薄玻璃：指针镜面高光走统一 composable（移动端 / 减少动态自动关闭）。
const { handlePointerMove } = usePointerSpecular();

defineProps<{
  show: boolean;
  top: number;
  left: number;
}>();

const emit = defineEmits<{
  action: [value: StudioAiAction];
}>();

const actions: Array<{ key: StudioAiAction; label: string }> = [
  { key: "polish", label: "润色改写" },
  { key: "grammar_fix", label: "语法纠错" },
  { key: "style_transform", label: "风格转换" },
  { key: "diagnose", label: "内容诊断" },
];
</script>

<template>
  <Transition name="selection-ai-pop">
    <div
      v-if="show"
      class="studio-selection-ai-toolbar glass-thin"
      :style="{ top: `${top}px`, left: `${left}px` }"
      @mousedown.prevent
      @pointermove="handlePointerMove">
      <button
        v-for="item in actions"
        :key="item.key"
        type="button"
        class="studio-selection-ai-toolbar__button"
        @click="emit('action', item.key)">
        {{ item.label }}
      </button>
    </div>
  </Transition>
</template>

<style scoped>
/* 颜色一律消费语义 token（票 #9 把创作区从旧青绿色板收敛到新体系）。
 * 悬浮控件用薄玻璃：材料（填充/模糊/边缘/噪点）来自 .glass-thin，这里只留布局。 */
.studio-selection-ai-toolbar {
  position: fixed;
  /* 高于捏捏面板(39)与角色(40)，确保写作页划词工具栏不被遮挡；低于收起把手(50)与弹窗(60)。 */
  z-index: 45;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  transform: translateX(-50%);
  transform-origin: 50% 100%;
  padding: 8px;
  border-radius: var(--radius-md);
}

.selection-ai-pop-enter-active,
.selection-ai-pop-leave-active {
  transition:
    opacity var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.selection-ai-pop-enter-from,
.selection-ai-pop-leave-to {
  opacity: 0;
  transform: translateX(-50%) translateY(4px) scale(0.96);
}

.studio-selection-ai-toolbar__button {
  min-height: 36px;
  border: 0;
  border-radius: var(--radius-sm);
  padding: 8px 12px;
  background: var(--color-surface-raised);
  color: var(--color-ink-muted);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

.studio-selection-ai-toolbar__button:active {
  transform: scale(0.96);
}

@media (hover: hover) and (pointer: fine) {
  .studio-selection-ai-toolbar__button:hover {
    background: var(--color-line-faint);
    color: var(--color-ink);
    transform: translateY(-1px);
  }
}

.studio-selection-ai-toolbar__button:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 1px;
}

@media (max-width: 820px) {
  .studio-selection-ai-toolbar {
    max-width: calc(100vw - 20px);
    flex-wrap: wrap;
    justify-content: center;
  }
}

@media (prefers-reduced-motion: reduce) {
  .selection-ai-pop-enter-active,
  .selection-ai-pop-leave-active,
  .studio-selection-ai-toolbar__button {
    transition: none;
  }

  .studio-selection-ai-toolbar__button:active,
  .studio-selection-ai-toolbar__button:hover {
    transform: none;
  }
}
</style>
