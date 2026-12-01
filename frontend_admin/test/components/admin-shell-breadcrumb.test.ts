import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * 后台外壳与面包屑的接线。
 *
 * 后台外壳依赖一整串 Nuxt 自动导入（路由、运行时配置、auth store、naive-ui 消息），
 * 单测挂不起来；这里读真实文件做结构断言 —— 拦的是"改了一半"：
 * 面包屑组件写好了但内容区顶部没挂，或者那句所有页面都一样的固定副标题还留着，
 * 与面包屑的层级语义重复。
 */
const shellVue = readFileSync(
  join(process.cwd(), 'app/components/admin/AdminShell.vue'),
  'utf8',
)
const adminCss = readFileSync(
  join(process.cwd(), 'app/assets/css/admin.css'),
  'utf8',
)

describe('后台外壳面包屑接线与瘦身', () => {
  it('内容区顶部渲染面包屑，且数据来自菜单层级（buildAdminBreadcrumb）且仅展示上级祖先避免与标题重复', () => {
    expect(shellVue).toContain('<AdminBreadcrumb')
    expect(shellVue).toContain('buildAdminBreadcrumb')
    expect(shellVue).toMatch(/ancestorBreadcrumbs/u)
    // 面包屑在页面标题之前。
    expect(shellVue.indexOf('<AdminBreadcrumb')).toBeLessThan(
      shellVue.indexOf('admin-page-title'),
    )
  })

  it('所有页面相同的固定副标题不再与面包屑重复', () => {
    expect(shellVue).not.toContain('基于 OpenAPI 契约接入后台管理能力')
  })

  it('移除顶栏全局硬重载「刷新」按钮，避免与页内数据刷新混淆', () => {
    expect(shellVue).not.toContain('router.go(0)')
    expect(shellVue).not.toMatch(/>刷新</u)
  })

  it('侧栏宽度收紧至 240px，移除中部悬浮菜单贴片，窄屏抽屉开关纳入顶栏最左侧', () => {
    expect(shellVue).toContain(':width="240"')
    expect(shellVue).not.toContain(':width="276"')
    expect(shellVue).not.toContain('admin-sider-tab')
    expect(adminCss).not.toContain('.admin-sider-tab')
    expect(adminCss).toMatch(/\.admin-sider\s*\{[^}]*width:\s*240px\s*!important/u)

    const headerStart = shellVue.indexOf('<header class="admin-header">')
    const menuBtnPos = shellVue.indexOf('admin-header__menu-btn')
    const titlePos = shellVue.indexOf('admin-page-title')
    expect(headerStart).toBeGreaterThan(-1)
    expect(menuBtnPos).toBeGreaterThan(headerStart)
    expect(menuBtnPos).toBeLessThan(titlePos)
  })
})
