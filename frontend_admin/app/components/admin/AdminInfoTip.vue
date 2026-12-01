<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { IconInfoCircle } from '@tabler/icons-vue'
import { NPopover } from 'naive-ui'

withDefaults(
  defineProps<{
    /** 纯文本说明；需要富内容时可直接使用默认插槽。 */
    text?: string
    /** 按钮的无障碍标签。 */
    label?: string
    /** 浮层最大宽度（px）。 */
    maxWidth?: number
    /** 弹出方向。 */
    placement?: 'top' | 'top-start' | 'top-end' | 'bottom' | 'bottom-start' | 'bottom-end' | 'left' | 'right'
  }>(),
  {
    text: '',
    label: '说明',
    maxWidth: 280,
    placement: 'top',
  },
)

const open = ref(false)
let openTimer: ReturnType<typeof setTimeout> | null = null
let closeTimer: ReturnType<typeof setTimeout> | null = null

function clearTimers() {
  if (openTimer !== null) {
    clearTimeout(openTimer)
    openTimer = null
  }
  if (closeTimer !== null) {
    clearTimeout(closeTimer)
    closeTimer = null
  }
}

function openImmediate() {
  clearTimers()
  open.value = true
}

function closeImmediate() {
  clearTimers()
  if (open.value) {
    open.value = false
    lastTipClosedAt = Date.now()
  }
}

function onMouseEnter() {
  if (closeTimer !== null) {
    clearTimeout(closeTimer)
    closeTimer = null
  }
  if (open.value) return
  if (Date.now() - lastTipClosedAt <= WARM_WINDOW_MS) {
    openImmediate()
    return
  }
  if (openTimer !== null) clearTimeout(openTimer)
  openTimer = setTimeout(() => {
    openTimer = null
    open.value = true
  }, OPEN_DELAY_MS)
}

function onMouseLeave() {
  if (openTimer !== null) {
    clearTimeout(openTimer)
    openTimer = null
  }
  if (!open.value) return
  closeTimer = setTimeout(() => {
    closeTimer = null
    open.value = false
    lastTipClosedAt = Date.now()
  }, CLOSE_DELAY_MS)
}

function cancelClose() {
  if (closeTimer !== null) {
    clearTimeout(closeTimer)
    closeTimer = null
  }
}

function toggle() {
  if (open.value) {
    closeImmediate()
    return
  }
  openImmediate()
}

onBeforeUnmount(clearTimers)
</script>

<script lang="ts">
/**
 * 同区连续悬停热窗：关闭任意一个圆圈 `i` 提示后的 350ms 内移到相邻提示，
 * 立即弹出（0ms 延迟），首次悬停仍保留 180ms 延迟防扫过误触。
 */
let lastTipClosedAt = 0
const OPEN_DELAY_MS = 180
const CLOSE_DELAY_MS = 100
const WARM_WINDOW_MS = 350
</script>

<template>
  <NPopover
    :show="open"
    trigger="manual"
    :placement="placement"
    :style="{ maxWidth: `${maxWidth}px` }"
    @clickoutside="closeImmediate"
  >
    <template #trigger>
      <button
        type="button"
        class="admin-info-tip"
        :aria-label="label"
        :aria-expanded="open ? 'true' : 'false'"
        @mouseenter="onMouseEnter"
        @mouseleave="onMouseLeave"
        @focus="openImmediate"
        @blur="closeImmediate"
        @click.stop="toggle"
        @keydown.escape="closeImmediate"
      >
        <IconInfoCircle :size="15" :stroke-width="1.75" aria-hidden="true" />
      </button>
    </template>

    <div
      class="admin-info-tip__content"
      @mouseenter="cancelClose"
      @mouseleave="onMouseLeave"
    >
      <slot>{{ text }}</slot>
    </div>
  </NPopover>
</template>
