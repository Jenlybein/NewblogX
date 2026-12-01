/**
 * 后台侧边栏导航与路由注册表（**唯一的一份**，ADR-0029）。
 *
 * 为什么合并掉 `siteSettings.ts`、全部收进本文件：
 * 此前路由清单分散在 `menu.ts`、`siteSettings.ts` 与多份测试硬编码里，每次加/搬一页
 * 要同步改 7–8 处文件。现在所有菜单节点、设置页组件映射、运行时配置切片归属、
 * 旧路由跳转表与公开页全部收进这一处注册表，由 `reconcileAdminRoutes` 一次性对账。
 *
 * 对外视图：
 *   - `ADMIN_NAV_TREE`：结构数据（支持多级分组、父项可只分组无 path、可选配置页元数据）；
 *   - `FLAT_NAV`：`flattenNav()` 产出的一维视图；
 *   - `ADMIN_NAV`：可导航项的扁平清单；
 *   - `buildAdminNavMenu()`：侧栏渲染视图（层级链分组 key、展开态、父项随子项高亮）；
 *   - `reconcileAdminRoutes()`：完整结构对账（路由↔文件、唯一性、跳转、单配置组件/无 tab、切片归属）。
 */
import {
  RUNTIME_CONFIG_SLICES,
  assertDisjointOwnership,
  type RuntimeSliceId,
} from './runtimeConfigOwnership'

export type AdminNavIcon =
  | 'chart'
  | 'shield'
  | 'article'
  | 'pin'
  | 'tag'
  | 'users'
  | 'settings'
  | 'photo'
  | 'bell'
  | 'database'
  | 'alert'

/** 菜单树节点。只负责分组的父项省略 `path`；配置页节点声明 `settingsComponent` 与可选 `slices`。 */
export interface AdminNavNode {
  label: string
  /** 自身页面的绝对路径；分组父项可省略，此时它不渲染页面也不算可导航项。 */
  path?: string
  icon: AdminNavIcon
  /** 若本页是配置页，声明 `components/settings/` 下的唯一组件名（不含 `.vue`）。 */
  settingsComponent?: string
  /** 若本页编辑运行时配置段，声明它拥有的切片 ID（见 `RUNTIME_CONFIG_SLICES`）。 */
  slices?: readonly RuntimeSliceId[]
  children?: AdminNavNode[]
}

/** 扁平 UI 清单里的一项（AdminShell 直接消费）。 */
export interface AdminNavItem {
  label: string
  path: string
  icon: AdminNavIcon
}

/**
 * 拍平视图的一项：路由 + 标题 + 父级归属。
 *
 * `parentPath` 是**直接父级**的路径；父级只分组时为空。需要完整祖先链时用 `navTrail()`。
 */
export interface AdminNavFlatItem {
  label: string
  path?: string
  icon: AdminNavIcon
  settingsComponent?: string
  slices?: readonly RuntimeSliceId[]
  parentLabel: string | null
  parentPath: string | null
  depth: number
  /** 是否在树里带子项（用来判定分组：分组可能没有 path，不能只看 path）。 */
  hasChildren: boolean
}

/** 不进菜单、但真实存在的旧地址跳转页（一跳到底，ADR-0029）。 */
export interface AdminRedirectRoute {
  /** 相对 app/pages，不含 `.vue`。 */
  pageFile: string
  /** 旧路由路径。 */
  from: string
  /** 目标路由路径（必须是 `ADMIN_NAV_TREE` 中的可导航路径）。 */
  to: string
}

/** 不挂在菜单里的公开/鉴权入口页（相对 app/pages，不含 `.vue`）。 */
export const ADMIN_PUBLIC_PAGES: readonly string[] = ['login', 'setup']

/**
 * 不挂在菜单里、但确实存在的旧地址跳转页清单（唯一事实源）。
 *
 * 每一个都是"页面搬了家、旧地址还活着"的产物（ADR-0029），一跳到底。
 */
export const ADMIN_REDIRECTS: readonly AdminRedirectRoute[] = [
  { pageFile: 'media/index', from: '/media', to: '/media/banners' },
  { pageFile: 'site/content-filter', from: '/site/content-filter', to: '/content/keywords' },
  { pageFile: 'site/publish', from: '/site/publish', to: '/content/publish' },
  { pageFile: 'content/review', from: '/content/review', to: '/review/article' },
  { pageFile: 'review/index', from: '/review', to: '/review/article' },
]

/** 跳转页文件名集合（供对账使用）。 */
export const ADMIN_REDIRECT_PAGES: ReadonlySet<string> = new Set(
  ADMIN_REDIRECTS.map((redirect) => redirect.pageFile),
)

/** 菜单树（唯一来源）。 */
export const ADMIN_NAV_TREE: AdminNavNode[] = [
  { label: '数据概览', path: '/', icon: 'chart' },
  {
    label: '审核',
    icon: 'shield',
    children: [
      { label: '图片审核', path: '/review/images', icon: 'shield' },
      { label: '关键词风险', path: '/review/content-filter', icon: 'shield' },
      { label: '文章审核', path: '/review/article', icon: 'shield' },
    ],
  },
  {
    label: '文章管理',
    icon: 'article',
    children: [
      { label: '文章列表', path: '/articles', icon: 'article' },
      { label: '热门置顶', path: '/articles/hot-top', icon: 'pin' },
      { label: '合集管理', path: '/articles/collections', icon: 'article' },
      { label: '项目管理', path: '/articles/projects', icon: 'article' },
      { label: '标签管理', path: '/articles/tags', icon: 'tag' },
      { label: '评论管理', path: '/articles/comments', icon: 'article' },
    ],
  },
  { label: '用户管理', path: '/users', icon: 'users' },
  {
    // 站点配置（ADR-0029 / ADR-0037）：按「谁受影响」分组，每页单组件、归属切片一目了然。
    label: '站点配置',
    icon: 'settings',
    children: [
      {
        label: '站点',
        icon: 'settings',
        children: [
          {
            label: '站点基础',
            path: '/site',
            icon: 'settings',
            settingsComponent: 'SettingsSiteBasics',
            slices: ['site.basics'],
          },
        ],
      },
      {
        label: '用户操作',
        icon: 'users',
        children: [
          {
            label: '登录设置',
            path: '/site/login',
            icon: 'settings',
            settingsComponent: 'SettingsSiteLogin',
            slices: ['site.login'],
          },
          {
            label: '私信设置',
            path: '/site/chat',
            icon: 'settings',
            settingsComponent: 'SettingsSiteChat',
            slices: ['site.chat'],
          },
          {
            label: '第三方登录',
            path: '/site/oauth',
            icon: 'settings',
            settingsComponent: 'SettingsOAuth',
            slices: ['oauth'],
          },
        ],
      },
      {
        label: '验证码与通知',
        icon: 'bell',
        children: [
          {
            label: '图形验证码',
            path: '/site/captcha',
            icon: 'settings',
            settingsComponent: 'SettingsCaptcha',
            slices: ['captcha'],
          },
          {
            label: '邮件',
            path: '/site/mail',
            icon: 'settings',
            settingsComponent: 'SettingsMail',
            slices: ['mail'],
          },
          {
            label: '短信',
            path: '/site/sms',
            icon: 'settings',
            settingsComponent: 'SettingsSMS',
            slices: ['sms'],
          },
        ],
      },
      {
        label: '内容修改与发布',
        icon: 'article',
        children: [
          {
            label: '关键词过滤',
            path: '/content/keywords',
            icon: 'article',
            settingsComponent: 'SettingsContentFilter',
            slices: ['content_filter.words'],
          },
          {
            label: '关键词白名单',
            path: '/content/keywords/whitelist',
            icon: 'article',
            settingsComponent: 'SettingsContentFilterWhitelist',
            slices: ['content_filter.whitelist'],
          },
          {
            label: '文章发布',
            path: '/content/publish',
            icon: 'article',
            settingsComponent: 'SettingsSitePublish',
            slices: ['site.article.publish'],
          },
          {
            label: '文章审核设置',
            icon: 'shield',
            children: [
              {
                label: '审核规则',
                path: '/site/article-review',
                icon: 'shield',
                settingsComponent: 'SettingsArticleReview',
                slices: ['site.article.review'],
              },
              {
                label: '关键词命中处理',
                path: '/site/article-review/keywords',
                icon: 'tag',
                settingsComponent: 'SettingsHitDisposition',
                slices: ['content_filter.auto_dispose'],
              },
            ],
          },
        ],
      },
      {
        label: '站点界面',
        icon: 'photo',
        children: [
          {
            label: '装饰',
            path: '/site/deco',
            icon: 'settings',
            settingsComponent: 'SettingsDeco',
            slices: ['deco'],
          },
          {
            label: '右栏卡片',
            path: '/site/sidebar-cards',
            icon: 'settings',
            settingsComponent: 'SidebarCardsEditor',
          },
        ],
      },
      {
        label: 'AI 助手',
        icon: 'settings',
        children: [
          {
            label: '基础与外观',
            path: '/site/ai',
            icon: 'settings',
            settingsComponent: 'SettingsAi',
            slices: ['ai.basics'],
          },
          {
            label: '模型与路由',
            path: '/site/ai/models',
            icon: 'settings',
            settingsComponent: 'SettingsAiModels',
            slices: ['ai.routing'],
          },
          {
            label: '智能体与工具',
            path: '/site/ai/agent',
            icon: 'settings',
            settingsComponent: 'SettingsAiAgent',
            slices: ['ai.agent'],
          },
          {
            label: '额度与策略',
            path: '/site/ai/quotas',
            icon: 'settings',
            settingsComponent: 'SettingsAiQuotas',
            slices: ['ai.quotas'],
          },
        ],
      },
      {
        label: '对象存储',
        path: '/site/storage',
        icon: 'settings',
        settingsComponent: 'SettingsStorage',
        slices: ['storage'],
      },
      {
        label: '日志',
        path: '/site/log',
        icon: 'settings',
        settingsComponent: 'SettingsLog',
        slices: ['log'],
      },
    ],
  },
  {
    label: '媒体运营',
    icon: 'photo',
    children: [
      { label: '轮播运营', path: '/media/banners', icon: 'photo' },
      { label: '图片资源库', path: '/media/images', icon: 'photo' },
    ],
  },
  {
    label: '合规与申诉',
    icon: 'alert',
    children: [{ label: '申诉处置', path: '/moderation/appeals', icon: 'alert' }],
  },
  { label: '全局通知', path: '/notifications', icon: 'bell' },
  {
    label: '日志中心',
    icon: 'database',
    children: [
      { label: '运行日志', path: '/logs', icon: 'database' },
      { label: '同步死信', path: '/logs/dead-letter', icon: 'alert' },
    ],
  },
]

/** 把菜单树拍平成一维视图（深度优先、父项在前）。 */
export function flattenNav(
  nodes: AdminNavNode[],
  depth = 0,
  parent: AdminNavNode | null = null,
): AdminNavFlatItem[] {
  const flat: AdminNavFlatItem[] = []

  for (const node of nodes) {
    flat.push({
      label: node.label,
      path: node.path,
      icon: node.icon,
      ...(node.settingsComponent ? { settingsComponent: node.settingsComponent } : {}),
      ...(node.slices ? { slices: node.slices } : {}),
      parentLabel: parent?.label ?? null,
      parentPath: parent?.path ?? null,
      depth,
      hasChildren: (node.children?.length ?? 0) > 0,
    })

    if (node.children && node.children.length > 0) {
      flat.push(...flattenNav(node.children, depth + 1, node))
    }
  }

  return flat
}

/** 拍平视图：菜单项 → 路由 → 标题 → 父级归属的唯一映射。 */
export const FLAT_NAV: AdminNavFlatItem[] = flattenNav(ADMIN_NAV_TREE)

/** 可导航项的扁平清单（AdminShell 直接消费）。 */
export const ADMIN_NAV: AdminNavItem[] = FLAT_NAV.filter(
  (item): item is AdminNavFlatItem & { path: string } => item.path !== undefined,
).map(({ label, path, icon }) => ({ label, path, icon }))

/** 按当前路由查激活项（精确匹配，未命中返回 undefined）。 */
export function navItemByPath(
  path: string,
  flat: AdminNavFlatItem[] = FLAT_NAV,
): AdminNavFlatItem | undefined {
  if (!path) return undefined
  return flat.find((item) => item.path === path)
}

/** 从路由反查祖先链（根 → 父，不含自身）。 */
export function navTrail(path: string, flat: AdminNavFlatItem[] = FLAT_NAV): AdminNavFlatItem[] {
  const index = flat.findIndex((item) => item.path !== undefined && item.path === path)
  if (index < 0) return []

  const trail: AdminNavFlatItem[] = []
  let depth = flat[index]!.depth

  for (let i = index - 1; i >= 0 && depth > 0; i -= 1) {
    const item = flat[i]!
    if (item.depth === depth - 1) {
      trail.unshift(item)
      depth -= 1
    }
  }

  return trail
}

/** 面包屑的一项（根 → 当前）。 */
export interface AdminBreadcrumbItem {
  label: string
  path: string | null
  current: boolean
}

/** 从路由推导面包屑：祖先链来自 `navTrail()`，当前项来自 `navItemByPath()`。 */
export function buildAdminBreadcrumb(
  path: string,
  flat: AdminNavFlatItem[] = FLAT_NAV,
): AdminBreadcrumbItem[] {
  const current = navItemByPath(path, flat)
  if (!current) return []

  return [
    ...navTrail(path, flat).map((item) => ({
      label: item.label,
      path: item.path ?? null,
      current: false,
    })),
    { label: current.label, path: null, current: true },
  ]
}

/** 分组节点的稳定 key（层级链，根 → 自身，避免多层同名串味）。 */
export function navGroupKey(chain: readonly string[]): string {
  return `group:${chain.join(' / ')}`
}

/** 当前路由所在的所有祖先分组 key（根 → 父）。 */
export function activeGroupKeys(path: string, flat: AdminNavFlatItem[] = FLAT_NAV): string[] {
  const keys: string[] = []
  const chain: string[] = []
  for (const item of navTrail(path, flat)) {
    chain.push(item.label)
    keys.push(navGroupKey(chain))
  }
  return keys
}

/** 路由变化时结算展开态：同路由不反弹手动收起，换路由并入新祖先链。 */
export function reconcileExpandedGroups(
  activePath: string,
  previousPath: string | null,
  expandedKeys: readonly string[],
  flat: AdminNavFlatItem[] = FLAT_NAV,
): string[] {
  if (previousPath !== null && activePath === previousPath) {
    return [...expandedKeys]
  }
  return [...new Set([...expandedKeys, ...activeGroupKeys(activePath, flat)])]
}

/** 侧栏渲染视图里的可导航链接。 */
export interface AdminNavMenuLink {
  kind: 'link'
  key: string
  label: string
  path: string
  icon: AdminNavIcon
  depth: number
  active: boolean
}

/** 侧栏渲染视图里的分组。 */
export interface AdminNavMenuGroup {
  kind: 'group'
  key: string
  label: string
  icon: AdminNavIcon
  path: string | null
  depth: number
  active: boolean
  expanded: boolean
  children: AdminNavMenuEntry[]
}

export type AdminNavMenuEntry = AdminNavMenuLink | AdminNavMenuGroup

function buildMenuEntry(
  node: AdminNavNode,
  activePath: string,
  expandedKeys: ReadonlySet<string>,
  depth: number,
  ancestors: readonly string[] = [],
): AdminNavMenuEntry | null {
  const childrenNodes = node.children ?? []

  if (childrenNodes.length === 0) {
    if (node.path === undefined) return null
    return {
      kind: 'link',
      key: node.path,
      label: node.label,
      path: node.path,
      icon: node.icon,
      depth,
      active: node.path === activePath,
    }
  }

  const chain = [...ancestors, node.label]
  const children = childrenNodes
    .map((child) => buildMenuEntry(child, activePath, expandedKeys, depth + 1, chain))
    .filter((entry): entry is AdminNavMenuEntry => entry !== null)
  const key = navGroupKey(chain)

  return {
    kind: 'group',
    key,
    label: node.label,
    icon: node.icon,
    path: node.path ?? null,
    depth,
    active: node.path === activePath || children.some((child) => child.active),
    expanded: expandedKeys.has(key),
    children,
  }
}

/** 把菜单树投影成侧栏渲染视图。 */
export function buildAdminNavMenu(
  tree: AdminNavNode[],
  activePath: string,
  expandedKeys: readonly string[] = [],
): AdminNavMenuEntry[] {
  const expanded = new Set(expandedKeys)
  return tree
    .map((node) => buildMenuEntry(node, activePath, expanded, 0))
    .filter((entry): entry is AdminNavMenuEntry => entry !== null)
}

/** 四条结构对账的结果；数组为空 / `hotTopOrder` 为 null 表示通过。 */
export interface AdminNavReconcile {
  missingPageFiles: string[]
  unreachablePages: string[]
  duplicatePaths: string[]
  nonAbsolutePaths: string[]
  hotTopOrder: string | null
}

/** 完整路由注册表对账结果（覆盖菜单、跳转页、设置页单组件/无 tab、切片归属）。 */
export interface AdminRoutesReconcile extends AdminNavReconcile {
  missingRedirectFiles: string[]
  invalidRedirectTargets: string[]
  settingsPageViolations: string[]
  sliceOwnershipConflicts: string[]
  unassignedSlices: string[]
}

function findDuplicates(paths: string[]): string[] {
  const seen = new Map<string, number>()
  for (const path of paths) {
    seen.set(path, (seen.get(path) ?? 0) + 1)
  }
  return [...seen.entries()].filter(([, count]) => count > 1).map(([path]) => path)
}

function hotTopOrderProblem(nav: AdminNavFlatItem[]): string | null {
  const articleIndex = nav.findIndex((item) => item.label === '文章管理')
  if (articleIndex < 0) return '菜单里必须有「文章管理」'

  const members: AdminNavFlatItem[] = []
  for (const item of nav.slice(articleIndex + 1)) {
    if (item.depth === 0) break
    members.push(item)
  }

  const hotTopIndex = members.findIndex((item) => item.label === '热门置顶')
  if (hotTopIndex < 0) return '「文章管理」组里必须有「热门置顶」'
  const ownPageIndex = members.findIndex((item) => item.path === '/articles')
  if (ownPageIndex >= 0 && hotTopIndex !== ownPageIndex + 1) {
    return '「热门置顶」必须紧跟在「文章列表」之后'
  }
  if (ownPageIndex < 0 && hotTopIndex !== 0) {
    return '「文章管理」组里「热门置顶」应排在第一个'
  }

  const hotTop = members[hotTopIndex]!
  if (hotTop.path !== '/articles/hot-top') {
    return '「热门置顶」的路径应是 /articles/hot-top'
  }
  return null
}

/** 在拍平视图上做路由 ↔ 页面文件的四条结构对账。 */
export function reconcileAdminNav(
  flat: AdminNavFlatItem[],
  pageFiles: string[],
): AdminNavReconcile {
  const navigable = flat.filter(
    (item): item is AdminNavFlatItem & { path: string } => item.path !== undefined,
  )

  const missingPageFiles = navigable
    .filter((item) => !pageFileCandidates(item.path).some((file) => pageFiles.includes(file)))
    .map((item) => `${item.label} ${item.path}`)

  const reachable = new Set<string>()
  for (const item of navigable) {
    for (const candidate of pageFileCandidates(item.path)) {
      reachable.add(candidate)
    }
  }

  const publicSet = new Set(ADMIN_PUBLIC_PAGES)
  const unreachablePages = pageFiles.filter(
    (file) => !publicSet.has(file) && !ADMIN_REDIRECT_PAGES.has(file) && !reachable.has(file),
  )

  return {
    missingPageFiles,
    unreachablePages,
    duplicatePaths: findDuplicates(navigable.map((item) => item.path)),
    nonAbsolutePaths: navigable
      .filter((item) => !item.path.startsWith('/'))
      .map((item) => item.path),
    hotTopOrder: hotTopOrderProblem(flat),
  }
}

/**
 * 唯一路由注册表总对账：
 *   1. 菜单 ↔ 页面文件双向覆盖、路径唯一、绝对路径、热门置顶顺序；
 *   2. 跳转页文件真实存在，且目标路径属于有效菜单路由（一跳到底）；
 *   3. 所有声明 `settingsComponent` 的配置页只 import 且渲染那一个 `components/settings/*`
 *      组件，页面内不出现 `NTabs` / `NTabPane` / `useState`（ADR-0029 约束 7）；
 *   4. `RUNTIME_CONFIG_SLICES` 同段互斥，且每条切片都在注册表里有对应页面。
 */
export function reconcileAdminRoutes(
  pageFiles: string[],
  readPageSource: (pageFile: string) => string,
  tree: AdminNavNode[] = ADMIN_NAV_TREE,
  redirects: readonly AdminRedirectRoute[] = ADMIN_REDIRECTS,
): AdminRoutesReconcile {
  const flat = flattenNav(tree)
  const base = reconcileAdminNav(flat, pageFiles)
  const pageSet = new Set(pageFiles)
  const navigablePaths = new Set(
    flat.filter((item): item is AdminNavFlatItem & { path: string } => item.path !== undefined).map((i) => i.path),
  )

  const missingRedirectFiles = redirects
    .filter((redirect) => !pageSet.has(redirect.pageFile))
    .map((redirect) => `${redirect.from} -> ${redirect.pageFile}`)

  const invalidRedirectTargets = redirects
    .filter((redirect) => !navigablePaths.has(redirect.to))
    .map((redirect) => `${redirect.from} -> ${redirect.to}`)

  const settingsPageViolations: string[] = []
  for (const item of flat) {
    if (!item.settingsComponent || !item.path) continue
    const matchedFile = pageFileCandidates(item.path).find((file) => pageSet.has(file))
    if (!matchedFile) continue
    const source = readPageSource(matchedFile)
    const importedSettings = [...source.matchAll(/~\/components\/settings\/(\w+)\.vue/gu)].map(
      (match) => match[1]!,
    )
    if (
      importedSettings.length !== 1 ||
      importedSettings[0] !== item.settingsComponent
    ) {
      settingsPageViolations.push(
        `${matchedFile}: 期望只导入 ${item.settingsComponent}，实际导入 [${importedSettings.join(', ')}]`,
      )
    }
    if (!new RegExp(`<${item.settingsComponent}(\\s|/|>)`, 'u').test(source)) {
      settingsPageViolations.push(`${matchedFile}: 模板未渲染 <${item.settingsComponent}>`)
    }
    if (/NTabs|NTabPane|useState/u.test(source)) {
      settingsPageViolations.push(`${matchedFile}: 配置页禁止使用页内 tab 或 useState`)
    }
  }

  const assignedSlices = new Set<string>()
  for (const item of flat) {
    for (const sliceId of item.slices ?? []) {
      assignedSlices.add(sliceId)
    }
  }
  const unassignedSlices = Object.keys(RUNTIME_CONFIG_SLICES).filter(
    (sliceId) => !assignedSlices.has(sliceId),
  )

  return {
    ...base,
    missingRedirectFiles,
    invalidRedirectTargets,
    settingsPageViolations,
    sliceOwnershipConflicts: assertDisjointOwnership(RUNTIME_CONFIG_SLICES).conflicts,
    unassignedSlices,
  }
}

/** 把菜单 path 映射成页面文件的相对路径候选（相对 app/pages，不含 `.vue`）。 */
export function pageFileCandidates(path: string): string[] {
  const clean = String(path ?? '').trim()
  if (clean === '' || clean === '/') {
    return ['index']
  }
  const trimmed = clean.replace(/^\/+|\/+$/g, '')
  if (!trimmed) {
    return ['index']
  }
  return [trimmed, `${trimmed}/index`]
}
