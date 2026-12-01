import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, reactive } from 'vue'
import ThemeToggle from '~/components/admin/ThemeToggle.vue'

vi.mock('naive-ui', () => ({
  NButton: defineComponent({
    name: 'NButton',
    setup(_, { slots, attrs }) {
      return () => h('button', { type: 'button', ...attrs }, [slots.icon?.(), slots.default?.()])
    },
  }),
  NIcon: defineComponent({
    name: 'NIcon',
    setup(_, { slots }) {
      return () => h('span', { class: 'n-icon' }, slots.default?.())
    },
  }),
}))

describe('ThemeToggle', () => {
  const toggleTheme = vi.fn()
  const store = reactive<{ theme: 'light' | 'dark'; toggleTheme: () => void }>({
    theme: 'light',
    toggleTheme,
  })

  beforeEach(() => {
    toggleTheme.mockReset()
    store.theme = 'light'
    vi.stubGlobal('useThemeStore', () => store)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('展示当前主题对应的切换标签并在点击时切换主题', async () => {
    const wrapper = mount(ThemeToggle)
    const button = wrapper.get('button.admin-theme-toggle')

    expect(button.attributes('aria-label')).toBe('切换到暗色主题')
    expect(wrapper.find('.tabler-icon-moon-stars').exists()).toBe(true)

    await button.trigger('click')
    expect(toggleTheme).toHaveBeenCalledTimes(1)

    store.theme = 'dark'
    await wrapper.vm.$nextTick()
    expect(button.attributes('aria-label')).toBe('切换到浅色主题')
  })
})
