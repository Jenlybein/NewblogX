import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import {
  ADMIN_NAV,
  ADMIN_NAV_TREE,
  ADMIN_REDIRECTS,
  FLAT_NAV,
  activeGroupKeys,
  buildAdminBreadcrumb,
  buildAdminNavMenu,
  flattenNav,
  navGroupKey,
  navItemByPath,
  navTrail,
  pageFileCandidates,
  reconcileAdminNav,
  reconcileAdminRoutes,
  reconcileExpandedGroups,
} from '../../app/utils/menu'
import type { AdminNavNode } from '../../app/utils/menu'

/**
 * 后台单源路由注册表与菜单对账（ADR-0029 / ADR-0037）。
 *
 * 不再镜像维护 40 行 `EXPECTED_ADMIN_NAV` / `EXPECTED_SECTIONS` 清单；
 * 用 `reconcileAdminRoutes` 一次验完路由↔页面双向覆盖、路径唯一、跳转一跳到底、
 * 配置页单组件/无 tab、以及运行时配置切片互斥与完整认领。
 */

const pagesDir = join(process.cwd(), 'app', 'pages')

function collectPageFiles(dir: string, prefix = ''): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name
    if (entry.isDirectory()) {
      out.push(...collectPageFiles(join(dir, entry.name), rel))
      continue
    }
    if (entry.name.endsWith('.vue')) {
      out.push(rel.slice(0, -'.vue'.length))
    }
  }
  return out
}

function readPageSource(pageFile: string): string {
  return readFileSync(join(pagesDir, `${pageFile}.vue`), 'utf8')
}

const pageFiles = collectPageFiles(pagesDir)

describe('后台单源路由注册表总对账（reconcileAdminRoutes）', () => {
  it('真实仓库路由、页面、跳转、配置页单组件与切片归属全部通过', () => {
    const report = reconcileAdminRoutes(pageFiles, readPageSource)
    expect(report).toEqual({
      missingPageFiles: [],
      unreachablePages: [],
      duplicatePaths: [],
      nonAbsolutePaths: [],
      hotTopOrder: null,
      missingRedirectFiles: [],
      invalidRedirectTargets: [],
      settingsPageViolations: [],
      sliceOwnershipConflicts: [],
      unassignedSlices: [],
    })
  })

  it('ADMIN_NAV 是 FLAT_NAV 可导航项的准确投影，且关键层级结构符合 ADR-0029 / ADR-0037', () => {
    const navigable = FLAT_NAV.filter((item) => item.path !== undefined).map(
      ({ label, path, icon }) => ({ label, path, icon }),
    )
    expect(ADMIN_NAV).toEqual(navigable)
    expect(ADMIN_NAV.length).toBeGreaterThan(20)

    // 关键层级：四级「站点配置 → 内容修改与发布 → 文章审核设置 → 审核规则 / 关键词命中处理」
    expect(navItemByPath('/site/article-review')).toMatchObject({
      label: '审核规则',
      parentLabel: '文章审核设置',
      depth: 3,
      settingsComponent: 'SettingsArticleReview',
    })
    expect(navItemByPath('/site/article-review/keywords')).toMatchObject({
      label: '关键词命中处理',
      parentLabel: '文章审核设置',
      depth: 3,
      settingsComponent: 'SettingsHitDisposition',
    })
    expect(activeGroupKeys('/site/article-review')).toEqual([
      'group:站点配置',
      'group:站点配置 / 内容修改与发布',
      'group:站点配置 / 内容修改与发布 / 文章审核设置',
    ])

    // 关键层级：站点配置 → AI 助手 四单组件子页，且站点基础不再持有 ai.enable（#535 / #538）
    expect(navItemByPath('/site')).toMatchObject({
      label: '站点基础',
      settingsComponent: 'SettingsSiteBasics',
      slices: ['site.basics'],
    })
    expect(navItemByPath('/site/ai')).toMatchObject({
      label: '基础与外观',
      parentLabel: 'AI 助手',
      depth: 2,
      settingsComponent: 'SettingsAi',
      slices: ['ai.basics'],
    })
    expect(navItemByPath('/site/ai/models')).toMatchObject({
      label: '模型与路由',
      parentLabel: 'AI 助手',
      depth: 2,
      settingsComponent: 'SettingsAiModels',
      slices: ['ai.routing'],
    })
    expect(navItemByPath('/site/ai/agent')).toMatchObject({
      label: '智能体与工具',
      parentLabel: 'AI 助手',
      depth: 2,
      settingsComponent: 'SettingsAiAgent',
      slices: ['ai.agent'],
    })
    expect(navItemByPath('/site/ai/quotas')).toMatchObject({
      label: '额度与策略',
      parentLabel: 'AI 助手',
      depth: 2,
      settingsComponent: 'SettingsAiQuotas',
      slices: ['ai.quotas'],
    })

    // 旧路由不在菜单里，全部登记在 ADMIN_REDIRECTS
    for (const redirect of ADMIN_REDIRECTS) {
      expect(navItemByPath(redirect.from)).toBeUndefined()
      expect(navItemByPath(redirect.to)).toBeDefined()
    }
  })

  it('reconcileAdminRoutes 能检出坏跳转、配置页导入多个组件、缺模板渲染、以及非法 tab/useState', () => {
    const syntheticTree: AdminNavNode[] = [
      {
        label: '文章管理',
        icon: 'article',
        children: [
          { label: '文章列表', path: '/articles', icon: 'article' },
          { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
        ],
      },
      {
        label: '坏设置页',
        path: '/site/bad',
        icon: 'settings',
        settingsComponent: 'SettingsMail',
      },
      {
        label: '缺文件设置页',
        path: '/site/missing',
        icon: 'settings',
        settingsComponent: 'SettingsSMS',
      },
    ]

    const sources: Record<string, string> = {
      'site/bad': `
        <script setup>
        import SettingsMail from '~/components/settings/SettingsMail.vue'
        import SettingsSMS from '~/components/settings/SettingsSMS.vue'
        const tab = useState('tab')
        </script>
        <template><NTabs /></template>
      `,
    }

    const report = reconcileAdminRoutes(
      ['articles', 'articles/hot-top', 'site/bad'],
      (file) => sources[file] ?? '',
      syntheticTree,
      [
        { pageFile: 'old/missing', from: '/old', to: '/nowhere' },
      ],
    )

    expect(report.missingRedirectFiles).toEqual(['/old -> old/missing'])
    expect(report.invalidRedirectTargets).toEqual(['/old -> /nowhere'])
    expect(report.settingsPageViolations).toHaveLength(3)
    expect(report.missingPageFiles).toEqual(['缺文件设置页 /site/missing'])
    expect(report.unassignedSlices.length).toBeGreaterThan(0)
  })
})

describe('flattenNav / navItemByPath / navTrail / buildAdminBreadcrumb', () => {
  it('flattenNav 深度优先拍平，并记录父级归属与深度', () => {
    const tree: AdminNavNode[] = [
      {
        label: '文章管理',
        path: '/articles',
        icon: 'article',
        children: [
          { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
          {
            label: '合集',
            icon: 'article',
            children: [{ label: '合集编排', path: '/collections', icon: 'article' }],
          },
        ],
      },
      { label: '空分组', icon: 'settings', children: [] },
    ]

    const flat = flattenNav(tree)
    expect(flat.map((item) => item.label)).toEqual([
      '文章管理',
      '热门置顶',
      '合集',
      '合集编排',
      '空分组',
    ])
    expect(flat.find((item) => item.label === '合集编排')).toMatchObject({
      parentLabel: '合集',
      parentPath: null,
      depth: 2,
    })
    expect(flattenNav([])).toEqual([])
  })

  it('navItemByPath / navTrail / buildAdminBreadcrumb 覆盖已知与未知路径', () => {
    expect(navItemByPath('')).toBeUndefined()
    expect(navItemByPath('/does-not-exist')).toBeUndefined()
    expect(navTrail('/does-not-exist')).toEqual([])
    expect(buildAdminBreadcrumb('/does-not-exist')).toEqual([])

    const crumb = buildAdminBreadcrumb('/site/deco')
    expect(crumb).toEqual([
      { label: '站点配置', path: null, current: false },
      { label: '站点界面', path: null, current: false },
      { label: '装饰', path: null, current: true },
    ])
  })
})

describe('侧栏视图与展开态（buildAdminNavMenu / reconcileExpandedGroups）', () => {
  it('层级链分组 key 互不串味，展开态遵循用户手动收起', () => {
    expect(navGroupKey(['站点配置', '站点'])).toBe('group:站点配置 / 站点')

    const entries = buildAdminNavMenu(
      ADMIN_NAV_TREE,
      '/site/deco',
      activeGroupKeys('/site/deco'),
    )
    const siteConfig = entries.find((entry) => entry.label === '站点配置')
    if (siteConfig?.kind !== 'group') throw new Error('「站点配置」应渲染成分组')
    expect(siteConfig.active).toBe(true)
    expect(siteConfig.expanded).toBe(true)

    const emptyFiltered = buildAdminNavMenu(
      [{ label: '无页面无子项', icon: 'settings' }],
      '/',
      [],
    )
    expect(emptyFiltered).toEqual([])

    // 同路由不反弹已手动收起的分组
    expect(reconcileExpandedGroups('/site/deco', '/site/deco', [])).toEqual([])
    // 切换路由时并入新祖先链
    expect(reconcileExpandedGroups('/site/deco', '/users', ['group:日志中心'])).toEqual([
      'group:日志中心',
      'group:站点配置',
      'group:站点配置 / 站点界面',
    ])
  })
})

describe('reconcileAdminNav 负向用例与 pageFileCandidates', () => {
  it('能检出缺失页面、孤立页面、重复路径、相对路径与热门置顶错位', () => {
    const broken = flattenNav([
      { label: '数据概览', path: '/', icon: 'chart' },
      { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
      { label: '运行日志', path: '/logs', icon: 'database' },
      { label: '重复项', path: '/logs', icon: 'database' },
      { label: '相对路径项', path: 'site', icon: 'settings' },
    ])

    const report = reconcileAdminNav(broken, ['index', 'articles', 'articles/hot-top', 'logs', 'orphan'])
    expect(report.unreachablePages).toEqual(['articles', 'orphan'])
    expect(report.missingPageFiles).toEqual(['相对路径项 site'])
    expect(report.duplicatePaths).toEqual(['/logs'])
    expect(report.nonAbsolutePaths).toEqual(['site'])
    expect(report.hotTopOrder).toContain('文章管理')

    // 热门置顶各种错位分支
    const noHotTop = flattenNav([
      {
        label: '文章管理',
        icon: 'article',
        children: [{ label: '文章列表', path: '/articles', icon: 'article' }],
      },
      { label: '用户管理', path: '/users', icon: 'users' },
    ])
    expect(reconcileAdminNav(noHotTop, ['articles', 'users']).hotTopOrder).toContain('热门置顶')

    const misplacedAfterOwn = flattenNav([
      {
        label: '文章管理',
        icon: 'article',
        children: [
          { label: '文章列表', path: '/articles', icon: 'article' },
          { label: '合集管理', path: '/articles/collections', icon: 'article' },
          { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
        ],
      },
    ])
    expect(reconcileAdminNav(misplacedAfterOwn, ['articles', 'articles/collections', 'articles/hot-top']).hotTopOrder).toContain('紧跟')

    const misplacedNoOwn = flattenNav([
      {
        label: '文章管理',
        icon: 'article',
        children: [
          { label: '合集管理', path: '/articles/collections', icon: 'article' },
          { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
        ],
      },
    ])
    expect(reconcileAdminNav(misplacedNoOwn, ['articles/collections', 'articles/hot-top']).hotTopOrder).toContain('第一个')

    const wrongPath = flattenNav([
      {
        label: '文章管理',
        icon: 'article',
        children: [
          { label: '文章列表', path: '/articles', icon: 'article' },
          { label: '热门置顶', path: '/articles/hot', icon: 'pin' },
        ],
      },
    ])
    expect(reconcileAdminNav(wrongPath, ['articles', 'articles/hot']).hotTopOrder).toContain('/articles/hot-top')
  })

  it('pageFileCandidates 覆盖根路径、空值、纯斜杠与常规路径', () => {
    expect(pageFileCandidates('/')).toEqual(['index'])
    expect(pageFileCandidates('')).toEqual(['index'])
    expect(pageFileCandidates(null as unknown as string)).toEqual(['index'])
    expect(pageFileCandidates('   ')).toEqual(['index'])
    expect(pageFileCandidates('///')).toEqual(['index'])
    expect(pageFileCandidates('/logs/')).toEqual(['logs', 'logs/index'])
    expect(pageFileCandidates('logs/dead-letter')).toEqual(['logs/dead-letter', 'logs/dead-letter/index'])
  })
})
