import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import TrendChart from '~/components/admin/TrendChart.vue'

const setOptionMock = vi.hoisted(() => vi.fn())
const resizeMock = vi.hoisted(() => vi.fn())
const disposeMock = vi.hoisted(() => vi.fn())

vi.mock('echarts/core', () => ({
  use: vi.fn(),
  init: vi.fn(() => ({
    setOption: setOptionMock,
    resize: resizeMock,
    dispose: disposeMock,
  })),
}))

vi.mock('echarts/charts', () => ({ LineChart: {} }))
vi.mock('echarts/components', () => ({ GridComponent: {}, TooltipComponent: {} }))
vi.mock('echarts/renderers', () => ({ CanvasRenderer: {} }))

const themeStore = reactive<{ theme: 'light' | 'dark' }>({ theme: 'light' })

describe('TrendChart 主题提示框与切换同步', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    themeStore.theme = 'light'
    document.documentElement.className = 'theme-light'
    vi.stubGlobal('useThemeStore', () => themeStore)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    document.documentElement.className = ''
  })

  it('非火花线模式给 ECharts tooltip 注入来自语义 token 的底色、边框与文字色', () => {
    const wrapper = mount(TrendChart, {
      props: {
        points: [{ date: '2026-11-10', count: 5 }],
        label: '访问量',
      },
    })

    expect(setOptionMock).toHaveBeenCalledTimes(1)
    const option = setOptionMock.mock.calls[0]![0]
    expect(option.tooltip).toMatchObject({
      trigger: 'axis',
      borderWidth: 1,
    })
    expect(option.tooltip).toHaveProperty('backgroundColor')
    expect(option.tooltip).toHaveProperty('borderColor')
    expect(option.tooltip.textStyle).toHaveProperty('color')

    wrapper.unmount()
    expect(disposeMock).toHaveBeenCalledTimes(1)
  })

  it('切换主题后等根节点类更新再重绘，避免读到旧主题 CSS 变量', async () => {
    const wrapper = mount(TrendChart, {
      props: {
        points: [{ date: '2026-11-10', count: 5 }],
        label: '访问量',
      },
    })
    expect(setOptionMock).toHaveBeenCalledTimes(1)

    // 模拟 useHead 异步切换根节点 class。
    themeStore.theme = 'dark'
    await nextTick()
    document.documentElement.className = 'theme-dark dark'

    await vi.waitFor(() => {
      expect(setOptionMock.mock.calls.length).toBeGreaterThanOrEqual(2)
    })

    wrapper.unmount()
  })
})
