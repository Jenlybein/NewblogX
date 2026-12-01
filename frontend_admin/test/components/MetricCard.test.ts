import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import MetricCard from '~/components/media/MetricCard.vue'

describe('MetricCard 动画帧清理', () => {
  let nextId = 1
  const scheduled = new Map<number, FrameRequestCallback>()
  let cancelSpy: ReturnType<typeof vi.fn>

  beforeEach(() => {
    nextId = 1
    scheduled.clear()
    cancelSpy = vi.fn((id: number) => {
      scheduled.delete(id)
    })
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      const id = nextId++
      scheduled.set(id, cb)
      return id
    })
    vi.stubGlobal('cancelAnimationFrame', cancelSpy)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('卸载时取消尚未结束的动画帧，避免内存泄漏与悬空回调', () => {
    const wrapper = mount(MetricCard, {
      props: { label: '累计访问', value: 120 },
    })
    expect(scheduled.size).toBe(1)
    const firstId = [...scheduled.keys()][0]!

    wrapper.unmount()
    expect(cancelSpy).toHaveBeenCalledWith(firstId)
    expect(scheduled.size).toBe(0)
  })

  it('数值重入更新时先取消上一轮未结束的动画帧，避免双循环抖动', async () => {
    const wrapper = mount(MetricCard, {
      props: { label: '累计访问', value: 100 },
    })
    const firstId = [...scheduled.keys()][0]!

    await wrapper.setProps({ value: 250 })
    await nextTick()

    expect(cancelSpy).toHaveBeenCalledWith(firstId)
    expect(scheduled.size).toBe(1)

    wrapper.unmount()
  })
})
