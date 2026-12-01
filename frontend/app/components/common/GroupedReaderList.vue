<script setup lang="ts">
import { computed, ref } from 'vue'
import { IconChevronDown } from '@tabler/icons-vue'
import FolderCardList from '~/components/common/FolderCardList.vue'
import type { CollectionCardView } from '~/utils/collection'
import type { GroupTreeData } from '~/types/api'

/**
 * 合集 / 项目列表的「按分组展示」（票 353）。
 *
 * 读者侧与后台的差别只有一条：**分组标题只是视觉分段**，不承担可见性语义：
 * 谁可见仍由列表端点决定，这里只决定"谁和谁在一起、谁在前"。
 *
 * 分组顺序与组内顺序都照后端给的来，前端不重排：顺序的唯一真相是归属表。
 *
 * 2026-11-12 重做：分组标题此前**一条样式都没有**（组件连 style 块都没有），
 * 渲染出来就是一行默认 h2；未分组的尾块又直接贴着上一组，两段糊成一片。
 * 现在标题是「记号 + 标题 + 发丝线 + 计数」的分段头，尾块用一条淡色细线
 * 居中托住「未分组」三字 —— 分隔线本身就是读者要的那条 `---- 未分组 ----`。
 *
 * 同日补「折叠分组」：标题行整行可点（透明按钮盖在标题上，键盘可聚焦），
 * 折叠只收起这一组的卡片，分组头与计数仍然可见；尾块的分隔线同样可折叠。
 * 状态只活在组件内（默认全展开）—— 换页回来重新展开，不替读者记偏好。
 */
const props = withDefaults(defineProps<{
  cards: CollectionCardView[]
  /** 分组读面；为空（还没加载 / 老数据）时退回"一整个平铺网格"。 */
  groups?: GroupTreeData | null
  label?: string
  /**
   * 列表容器的 data 标记（两个调用方各自的观测点）。
   *
   * 之前写死 `data-collection-list`，项目页因此静默丢了自己的标记 ——
   * 这种"共用组件把调用方的身份写死"的问题在 e2e 里才会暴露。
   */
  listRole?: string
}>(), {
  groups: null,
  label: '专题',
  listRole: 'collection',
})

/** 尾块的折叠键：分组 id 是后端给的字符串，撞不上。 */
const TRAILING_KEY = 'trailing'

/** 折叠状态：键是分组 id（尾块用 `trailing`），值 true = 已折叠。 */
const collapsed = ref<Record<string, boolean>>({})

function isCollapsed(key: string) {
  return Boolean(collapsed.value[key])
}

function toggle(key: string) {
  collapsed.value = { ...collapsed.value, [key]: !collapsed.value[key] }
}

/** 面板 id：`aria-controls` 要指向一个真实存在的元素。 */
function panelId(key: string) {
  return `reader-group-panel-${key}`
}

/** 把卡片按分组归位；分组里没有卡片的段整段不渲染。 */
const sections = computed(() => {
  const byId = new Map(props.cards.map(card => [card.id, card]))
  const placed = new Set<string>()

  const grouped = (props.groups?.groups ?? [])
    .map(group => {
      const cards = (group.items ?? [])
        .map(item => byId.get(item.owner_id))
        .filter((card): card is CollectionCardView => Boolean(card))
      cards.forEach(card => placed.add(card.id))
      return { id: group.id, title: group.title, cards }
    })
    // 空分组在读者侧不渲染：只有标题、下面什么都没有的分段只会让页面看起来坏了。
    .filter(section => section.cards.length > 0)

  // 尾块：未分组 + 分组读面里没有的卡片（新建成还没进过分组）。
  const trailing: CollectionCardView[] = []
  for (const item of props.groups?.ungrouped ?? []) {
    const card = byId.get(item.owner_id)
    if (card && !placed.has(card.id)) {
      trailing.push(card)
      placed.add(card.id)
    }
  }
  for (const card of props.cards) {
    if (!placed.has(card.id)) trailing.push(card)
  }

  return { grouped, trailing }
})

/** 尾块的分隔线只在"上面确实有分组"时才画：整页都没有分组时它就是普通列表。 */
const showTrailingDivider = computed(() => sections.value.grouped.length > 0)
</script>

<template>
  <div class="grouped-reader-list">
    <section
      v-for="section in sections.grouped"
      :key="section.id"
      class="grouped-reader-list__section"
      :data-role="`reader-group-${section.id}`">
      <header
        class="grouped-reader-list__head"
        :class="{ 'is-collapsed': isCollapsed(section.id) }">
        <!-- 整行可点：透明按钮盖在内容上，既保留 h2 语义，又让命中区覆盖整行。 -->
        <button
          type="button"
          class="grouped-reader-list__toggle"
          :aria-expanded="!isCollapsed(section.id)"
          :aria-controls="panelId(section.id)"
          :aria-label="`${isCollapsed(section.id) ? '展开' : '收起'}分组：${section.title}`"
          @click="toggle(section.id)" />
        <span class="grouped-reader-list__mark" aria-hidden="true" />
        <h2 class="grouped-reader-list__title">{{ section.title }}</h2>
        <span class="grouped-reader-list__line" aria-hidden="true" />
        <span class="grouped-reader-list__count">{{ section.cards.length }} 个{{ label }}</span>
        <IconChevronDown class="grouped-reader-list__chevron" aria-hidden="true" />
      </header>
      <div
        :id="panelId(section.id)"
        class="grouped-reader-list__panel"
        :class="{ 'is-collapsed': isCollapsed(section.id) }"
        :inert="isCollapsed(section.id) ? true : undefined">
        <div class="grouped-reader-list__panel-clip">
          <div class="grouped-reader-list__panel-body">
            <FolderCardList
              :cards="section.cards"
              :data-collection-list="listRole === 'collection' ? 'true' : undefined"
              :data-project-list="listRole === 'project' ? 'true' : undefined" />
          </div>
        </div>
      </div>
    </section>

    <!-- 尾块：淡色细线 + 居中标签，把"没归进任何分组"的内容与上一组隔开。 -->
    <section v-if="sections.trailing.length" class="grouped-reader-list__section" data-role="reader-group-trailing">
      <header v-if="showTrailingDivider" class="grouped-reader-list__divider">
        <span class="grouped-reader-list__divider-line" aria-hidden="true" />
        <button
          type="button"
          class="grouped-reader-list__divider-toggle"
          :class="{ 'is-collapsed': isCollapsed(TRAILING_KEY) }"
          :aria-expanded="!isCollapsed(TRAILING_KEY)"
          :aria-controls="panelId(TRAILING_KEY)"
          :aria-label="`${isCollapsed(TRAILING_KEY) ? '展开' : '收起'}未分组`"
          @click="toggle(TRAILING_KEY)">
          <IconChevronDown class="grouped-reader-list__chevron" aria-hidden="true" />
          <span class="grouped-reader-list__divider-label">未分组</span>
        </button>
        <span class="grouped-reader-list__divider-line" aria-hidden="true" />
      </header>
      <div
        :id="panelId(TRAILING_KEY)"
        class="grouped-reader-list__panel"
        :class="{ 'is-collapsed': isCollapsed(TRAILING_KEY) }"
        :inert="isCollapsed(TRAILING_KEY) ? true : undefined">
        <div class="grouped-reader-list__panel-clip">
          <div class="grouped-reader-list__panel-body">
            <FolderCardList
              :cards="sections.trailing"
              :data-collection-list="listRole === 'collection' ? 'true' : undefined"
              :data-project-list="listRole === 'project' ? 'true' : undefined" />
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* 一组一段：段距比卡片行距大一档，分组之间才不会读成同一张网格。 */
.grouped-reader-list {
  display: flex;
  flex-direction: column;
  gap: clamp(2.5rem, 5vw, 3.75rem);
}

.grouped-reader-list__section {
  display: flex;
  min-width: 0;
  flex-direction: column;
  /* 段距挪进 .panel-body 的 padding-top（见下）：收起时随裁剪一起消失，不留空档。 */
  gap: 0;
}

/*
 * 折叠（票 437）：卡片区常驻 DOM，靠轨道 0fr ↔ 1fr 收起，不再整块 display 切换
 * （后者会让让出的空间在一帧里"啪"地消失，卡片也直接卸载）。展开 200ms / 收起
 * 120ms（过渡以目标态声明为准），内容只做 120ms opacity；承载层 overflow:hidden +
 * min-height:0 是 0fr 真能收成 0 的前提。收起态同时挂 inert（组件模板），
 * 容器仍挂载但不可聚焦、不进读屏。
 */
.grouped-reader-list__panel {
  display: grid;
  grid-template-rows: 1fr;
  min-width: 0;
  transition: grid-template-rows var(--motion-base) var(--motion-ease);
}

.grouped-reader-list__panel.is-collapsed {
  grid-template-rows: 0fr;
  transition: grid-template-rows var(--motion-fast) var(--motion-ease);
}

.grouped-reader-list__panel-clip {
  overflow: hidden;
  min-height: 0;
  opacity: 1;
  transition: opacity var(--motion-fast) var(--motion-ease);
}

.grouped-reader-list__panel.is-collapsed .grouped-reader-list__panel-clip {
  opacity: 0;
}

/* 组标题与卡片之间的段距：折叠时这块 padding 跟着轨道一起收掉。 */
.grouped-reader-list__panel-body {
  padding-top: 1.5rem;
}

/* 减少动态：这一块整段即时（不是放慢），就近兜底。 */
@media (prefers-reduced-motion: reduce) {
  .grouped-reader-list__panel,
  .grouped-reader-list__panel.is-collapsed,
  .grouped-reader-list__panel-clip {
    transition: none;
  }
}

/*
 * 分段头：记号 + 标题 + 一条吃掉剩余宽度的发丝线 + 计数 + 折叠箭头。
 * 线不是装饰：它把"标题"和"计数"钉在同一行，读者一眼能看出这一行属于下面那组卡片。
 */
.grouped-reader-list__head {
  position: relative;
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 0.875rem;
  border-radius: var(--radius-sm);
}

/* 透明按钮铺满整行：点击标题、计数、空白处都能折叠，而不只是箭头。 */
.grouped-reader-list__toggle {
  position: absolute;
  inset: -0.375rem -0.5rem;
  z-index: 2;
  padding: 0;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  cursor: pointer;
  transition: background-color var(--motion-fast) var(--motion-ease);
}

.grouped-reader-list__toggle:active {
  background-color: var(--color-bg-subtle);
}

.grouped-reader-list__toggle:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.grouped-reader-list__mark {
  width: 0.5rem;
  height: 0.5rem;
  flex: 0 0 auto;
  background: var(--color-ink);
}

.grouped-reader-list__title {
  margin: 0;
  color: var(--color-ink);
  font-family: var(--font-sans);
  font-size: clamp(1.125rem, 1.6vw, 1.375rem);
  font-weight: 700;
  letter-spacing: var(--type-tracking-sm);
  line-height: var(--type-leading-sm);
  text-wrap: balance;
}

.grouped-reader-list__line {
  flex: 1 1 auto;
  min-width: 1.5rem;
  height: 1px;
  background: var(--color-line);
}

.grouped-reader-list__count {
  flex: 0 0 auto;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  letter-spacing: 0.1em;
  white-space: nowrap;
}

/* 箭头：折叠时转 90°，颜色随悬停加深（仅限精细指针设备，避免触屏残留）。 */
.grouped-reader-list__chevron {
  flex: 0 0 auto;
  width: 1rem;
  height: 1rem;
  color: var(--color-ink-faint);
  transition: transform var(--motion-fast) var(--motion-ease), color var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .grouped-reader-list__head:hover .grouped-reader-list__chevron,
  .grouped-reader-list__divider-toggle:hover .grouped-reader-list__chevron {
    color: var(--color-ink);
  }
}

.grouped-reader-list__head.is-collapsed .grouped-reader-list__chevron,
.grouped-reader-list__divider-toggle.is-collapsed .grouped-reader-list__chevron {
  transform: rotate(-90deg);
}

/* 尾块分隔线：两侧淡色细线，中间是标签本身 —— 线一定要比分组头的更淡。 */
.grouped-reader-list__divider {
  display: flex;
  align-items: center;
  gap: 1rem;
}

.grouped-reader-list__divider-line {
  flex: 1 1 auto;
  height: 1px;
  background: var(--color-line-faint);
}

.grouped-reader-list__divider-toggle {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 0.375rem;
  min-height: 2.75rem;
  padding: 0.25rem 0.75rem;
  border: 0;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-ink-muted);
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .grouped-reader-list__divider-toggle:hover {
    background: var(--color-bg-subtle);
    color: var(--color-ink);
  }
}

.grouped-reader-list__divider-toggle:active {
  background: var(--color-bg-subtle);
  transform: scale(0.97);
}

@media (prefers-reduced-motion: reduce) {
  .grouped-reader-list__divider-toggle:active {
    transform: none;
  }
}

.grouped-reader-list__divider-toggle:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.grouped-reader-list__divider-toggle .grouped-reader-list__chevron {
  width: 0.75rem;
  height: 0.75rem;
}

.grouped-reader-list__divider-label {
  color: currentColor;
  font-family: var(--font-mono);
  font-size: 0.6875rem;
  font-weight: 500;
  letter-spacing: 0.18em;
  text-transform: uppercase;
  white-space: nowrap;
}

/* 窄屏：分段头允许计数掉到第二行，标题不被挤成竖排。 */
@media (max-width: 640px) {
  .grouped-reader-list__head {
    flex-wrap: wrap;
    gap: 0.5rem 0.75rem;
  }

  .grouped-reader-list__line {
    order: 3;
    flex-basis: 100%;
  }
}
</style>
