import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'

vi.mock('naive-ui', async () => {
  const popoverStub = defineComponent({
    name: 'NPopover',
    props: {
      show: { type: Boolean, default: false },
      placement: { type: String, default: 'top' },
    },
    emits: ['clickoutside'],
    setup(props, { slots }) {
      return () =>
        h('span', { 'data-popover-show': String(props.show), 'data-placement': props.placement }, [
          slots.trigger?.(),
          props.show ? h('div', { role: 'tooltip', 'data-role': 'info-tip-popup' }, slots.default?.()) : null,
        ])
    },
  })

  return { NPopover: popoverStub }
})

describe('AdminInfoTip', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('默认带有 aria-label="说明"，支持键盘聚焦与 Escape 关闭', async () => {
    const wrapper = mount(AdminInfoTip, {
      props: { text: '修改后立即生效，无需重启服务。' },
    })

    const btn = wrapper.get('button.admin-info-tip')
    expect(btn.attributes('aria-label')).toBe('说明')
    expect(btn.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-role="info-tip-popup"]').exists()).toBe(false)

    await btn.trigger('focus')
    expect(btn.attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[data-role="info-tip-popup"]').text()).toContain('修改后立即生效，无需重启服务。')

    await btn.trigger('keydown', { key: 'Escape' })
    expect(btn.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-role="info-tip-popup"]').exists()).toBe(false)

    await btn.trigger('focus')
    expect(btn.attributes('aria-expanded')).toBe('true')
    await btn.trigger('blur')
    expect(btn.attributes('aria-expanded')).toBe('false')
  })

  it('点击可切换显示/收起，支持自定义无障碍标签与插槽内容', async () => {
    const wrapper = mount(AdminInfoTip, {
      props: { label: '限流说明' },
      slots: { default: () => '填 0 表示不限制每日次数。' },
    })

    const btn = wrapper.get('button.admin-info-tip')
    expect(btn.attributes('aria-label')).toBe('限流说明')

    await btn.trigger('click')
    expect(wrapper.get('[data-role="info-tip-popup"]').text()).toContain('填 0 表示不限制每日次数。')

    await btn.trigger('click')
    expect(wrapper.find('[data-role="info-tip-popup"]').exists()).toBe(false)
  })

  it('鼠标悬停经短暂延迟后展示，离开后收起，连续悬停相邻提示即时切换', async () => {
    // 越过上一个用例关闭提示留下的热窗，模拟首次冷悬停。
    vi.advanceTimersByTime(500)
    const first = mount(AdminInfoTip, { props: { text: '第一条说明' } })
    const second = mount(AdminInfoTip, { props: { text: '第二条说明' } })

    const btn1 = first.get('button.admin-info-tip')
    await btn1.trigger('mouseenter')
    // 首次悬停不立即抢弹（防扫过误触）。
    expect(first.find('[data-role="info-tip-popup"]').exists()).toBe(false)

    vi.advanceTimersByTime(200)
    await nextTick()
    expect(first.get('[data-role="info-tip-popup"]').text()).toContain('第一条说明')

    // 离开第一个提示并完成关闭。
    await btn1.trigger('mouseleave')
    vi.advanceTimersByTime(150)
    await nextTick()
    expect(first.find('[data-role="info-tip-popup"]').exists()).toBe(false)

    // 紧接着悬停第二个提示：热窗内立即展示。
    await second.get('button.admin-info-tip').trigger('mouseenter')
    await nextTick()
    expect(second.get('[data-role="info-tip-popup"]').text()).toContain('第二条说明')
  })
})
