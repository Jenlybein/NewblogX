import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import SettingRow from '~/components/admin/SettingRow.vue'

vi.mock('naive-ui', async () => {
  const popoverStub = defineComponent({
    name: 'NPopover',
    props: { show: { type: Boolean, default: false } },
    setup(props, { slots }) {
      return () =>
        h('span', [
          slots.trigger?.(),
          props.show ? h('div', { role: 'tooltip' }, slots.default?.()) : null,
        ])
    },
  })
  return { NPopover: popoverStub }
})

describe('SettingRow', () => {
  it('水平呈现左侧标签与右侧控件，带 tip 时展示圆圈 i 提示按钮', async () => {
    const wrapper = mount(SettingRow, {
      props: {
        label: '开启评论审核',
        tip: '开启后新评论进入人工队列。',
        forId: 'comment-audit-switch',
      },
      slots: {
        default: () => h('input', { id: 'comment-audit-switch', type: 'checkbox' }),
      },
    })

    const label = wrapper.get('label.admin-setting-row__label')
    expect(label.text()).toBe('开启评论审核')
    expect(label.attributes('for')).toBe('comment-audit-switch')

    const tipBtn = wrapper.get('button.admin-info-tip')
    expect(tipBtn.attributes('aria-label')).toBe('说明')
    await tipBtn.trigger('click')
    expect(wrapper.text()).toContain('开启后新评论进入人工队列。')

    expect(wrapper.find('input#comment-audit-switch').exists()).toBe(true)
  })

  it('不传 tip 时不渲染提示按钮，支持可选补充说明文本', () => {
    const wrapper = mount(SettingRow, {
      props: {
        label: '每日限额',
        description: '填 0 表示不限制',
      },
      slots: {
        default: () => h('span', '控件'),
      },
    })

    expect(wrapper.find('button.admin-info-tip').exists()).toBe(false)
    expect(wrapper.get('.admin-setting-row__desc').text()).toBe('填 0 表示不限制')
    expect(wrapper.get('.admin-setting-row__control').text()).toBe('控件')
  })
})
