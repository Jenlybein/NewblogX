<script setup lang="ts">
import {
  NButton,
  NCard,
  NCheckbox,
  NCheckboxGroup,
  NForm,
  NInput,
  NInputNumber,
  NSelect,
  NSwitch,
  NTag,
} from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import { useRuntimeSectionEditor } from '~/composables/useRuntimeSectionEditor'
import type { AIRuntimeConfig } from '~/types/api'

const AGENT_TOOL_ITEMS = [
  {
    name: 'search_articles',
    label: '检索公开文章',
    desc: '按关键词、标签与排序检索已发布且公开可见的站内文章',
  },
  {
    name: 'get_article_outline',
    label: '读取文章章节大纲',
    desc: '只读单篇公开文章的标题、摘要与 H1–H3 目录结构',
  },
  {
    name: 'search_authors',
    label: '检索公开作者',
    desc: '按昵称检索活跃作者（严格脱敏，绝不返回手机号、邮箱或 IP）',
  },
  {
    name: 'get_author_articles',
    label: '查看作者公开文章',
    desc: '查询指定作者已发布且公开可见的代表作与最新文章',
  },
  {
    name: 'list_collections',
    label: '浏览合集与项目',
    desc: '列出站内公开展示中的合集与项目卡片列表',
  },
  {
    name: 'get_collection_outline',
    label: '读取合集/项目目录树',
    desc: '返回公开合集或项目的完整嵌套章节树与文章链接',
  },
  {
    name: 'list_tags',
    label: '列出启用标签',
    desc: '返回站点当前启用的标签列表供检索与主题导览使用',
  },
  {
    name: 'get_hot_articles',
    label: '查看热门文章',
    desc: '读取首页热门置顶与高阅读量的公开文章',
  },
] as const

const ALL_TOOL_NAMES = AGENT_TOOL_ITEMS.map(item => item.name)

const AGENT_CLIENT_ACTION_ITEMS = [
  {
    name: 'navigate_page',
    label: '站内页面跳转',
    tier: '自动',
    requiresConfirm: false,
    desc: '仅允许跳转到本站读者页白名单相对路径，严禁外链与后台路径',
  },
  {
    name: 'scroll_to_heading',
    label: '滚动到文章章节',
    tier: '自动',
    requiresConfirm: false,
    desc: '在文章阅读页平滑滚动到指定 H1–H3 章节标题并高亮',
  },
  {
    name: 'set_theme',
    label: '切换浅色/深色主题',
    tier: '自动',
    requiresConfirm: false,
    desc: '切换读者站界面的浅色、深色或跟随系统模式',
  },
  {
    name: 'open_modal',
    label: '打开登录弹窗',
    tier: '自动',
    requiresConfirm: false,
    desc: '在未登录或需要身份验证时唤起站内登录弹窗',
  },
  {
    name: 'like_article',
    label: '点赞文章',
    tier: '需确认',
    requiresConfirm: true,
    desc: '在对话中生成确认卡片，用户点击确认后才提交点赞',
  },
  {
    name: 'bookmark_article',
    label: '收藏文章',
    tier: '需确认',
    requiresConfirm: true,
    desc: '在对话中生成确认卡片，用户点击确认后才收藏到默认收藏夹',
  },
  {
    name: 'follow_author',
    label: '关注作者',
    tier: '需确认',
    requiresConfirm: true,
    desc: '在对话中生成确认卡片，用户点击确认后才发起关注',
  },
  {
    name: 'create_draft_with_outline',
    label: '按大纲新建草稿',
    tier: '需确认',
    requiresConfirm: true,
    desc: '在对话中生成确认卡片，用户确认后创建草稿并前往写作页',
  },
] as const

const ALL_CLIENT_ACTION_NAMES = AGENT_CLIENT_ACTION_ITEMS.map(item => item.name)

const DOM_ALLOWED_ACTION_ITEMS = [
  {
    name: 'like_favorite',
    label: '点赞与收藏',
    tier: '直接执行',
    tagType: 'success' as const,
    desc: '文章点赞、取消点赞、收藏到收藏夹与取消收藏；开启后直接执行，不弹确认槽',
  },
  {
    name: 'folder_manage',
    label: '收藏夹与分类管理',
    tier: '需确认',
    tagType: 'warning' as const,
    desc: '新建、改名或删除收藏夹与文章分类，以及向文件夹增删内容；执行前弹确认槽',
  },
  {
    name: 'relation_single',
    label: '单个关注 / 取关',
    tier: '需确认',
    tagType: 'warning' as const,
    desc: '按明确指令关注/取关作者或单个移除粉丝（批量取关恒定硬禁止）',
  },
  {
    name: 'article_write',
    label: '写作与文章管理',
    tier: '需确认',
    tagType: 'warning' as const,
    desc: '写作页填正文、保存草稿、发布或管理文章；发布与删除按钮强制弹确认槽',
  },
  {
    name: 'comment_post',
    label: '发表 / 回复评论',
    tier: '默认关',
    tagType: 'default' as const,
    desc: '默认关闭以保留真实人工评论；开启后发表、回复或删除评论仍需用户确认',
  },
  {
    name: 'direct_message',
    label: '发送私信',
    tier: '默认关',
    tagType: 'default' as const,
    desc: '默认关闭以防代发社交私信；开启后发送私信仍需用户确认',
  },
] as const

const ALL_DOM_ACTION_NAMES = DOM_ALLOWED_ACTION_ITEMS.map(item => item.name)
const DEFAULT_DOM_ACTION_NAMES = [
  'article_write',
  'folder_manage',
  'like_favorite',
  'relation_single',
] as const

const DOM_AGENT_SCOPE_OPTIONS = [
  { label: '关闭（所有角色禁用）', value: 'disabled' },
  { label: '仅站长（默认，按下方勾选能力生效）', value: 'admin_only' },
  { label: '已登录用户（普通用户与站长共用下方勾选能力，严禁匿名）', value: 'authenticated_users' },
]

function normalizeDomAgentScope(raw: unknown): AIRuntimeConfig['agent']['dom_agent_scope'] {
  if (raw === 'disabled' || raw === 'admin_only' || raw === 'authenticated_users') {
    return raw
  }
  return 'admin_only'
}

const DEFAULT_AGENT: AIRuntimeConfig['agent'] = {
  explore_enabled: true,
  companion_enabled: true,
  faq_enabled: true,
  client_actions_enabled: true,
  enabled_tools: [...ALL_TOOL_NAMES],
  enabled_client_actions: [...ALL_CLIENT_ACTION_NAMES],
  max_tool_steps: 3,
  site_faq: '',
  dom_agent_scope: 'admin_only',
  dom_allowed_actions: [...DEFAULT_DOM_ACTION_NAMES],
  dom_max_concurrent_runs: 5,
  dom_admin_max_steps: 8,
  dom_user_max_steps: 4,
  dom_daily_user_limit: 5,
}

const whitelistView = ref<'tools' | 'actions' | 'dom'>('tools')

// 归属切片 `ai.agent`：管理智能体 4 项能力开关、只读工具白名单、前端动作白名单、PageAgent 可配置能力、最大工具调用轮数、页面 DOM 操控风控与站点客服 FAQ。
const { data: config, loading, saving, loaded, save } = useRuntimeSectionEditor('ai.agent', {
  loadErrorMessage: '智能体与工具配置加载失败',
  saveSuccessMessage: '智能体与工具配置已保存',
  hydrate(raw) {
    const src = raw.agent ?? DEFAULT_AGENT
    return {
      ...raw,
      agent: {
        explore_enabled: src.explore_enabled ?? true,
        companion_enabled: src.companion_enabled ?? true,
        faq_enabled: src.faq_enabled ?? true,
        client_actions_enabled: src.client_actions_enabled ?? true,
        enabled_tools: Array.isArray(src.enabled_tools) ? [...src.enabled_tools] : [],
        enabled_client_actions: Array.isArray(src.enabled_client_actions)
          ? [...src.enabled_client_actions]
          : [...ALL_CLIENT_ACTION_NAMES],
        max_tool_steps:
          typeof src.max_tool_steps === 'number' && src.max_tool_steps >= 1 && src.max_tool_steps <= 5
            ? src.max_tool_steps
            : 3,
        site_faq: src.site_faq ?? '',
        dom_agent_scope: normalizeDomAgentScope(src.dom_agent_scope),
        dom_allowed_actions: Array.isArray(src.dom_allowed_actions)
          ? [...src.dom_allowed_actions]
          : [...DEFAULT_DOM_ACTION_NAMES],
        dom_max_concurrent_runs:
          typeof src.dom_max_concurrent_runs === 'number' &&
          src.dom_max_concurrent_runs >= 1 &&
          src.dom_max_concurrent_runs <= 50
            ? src.dom_max_concurrent_runs
            : 5,
        dom_admin_max_steps:
          typeof src.dom_admin_max_steps === 'number' &&
          src.dom_admin_max_steps >= 1 &&
          src.dom_admin_max_steps <= 12
            ? src.dom_admin_max_steps
            : 8,
        dom_user_max_steps:
          typeof src.dom_user_max_steps === 'number' &&
          src.dom_user_max_steps >= 1 &&
          src.dom_user_max_steps <= 6
            ? src.dom_user_max_steps
            : 4,
        dom_daily_user_limit:
          typeof src.dom_daily_user_limit === 'number' &&
          src.dom_daily_user_limit >= 0 &&
          src.dom_daily_user_limit <= 9999
            ? src.dom_daily_user_limit
            : 5,
      },
    }
  },
})

const isDomDisabled = computed(() => config.value?.agent?.dom_agent_scope === 'disabled')

function updateEnabledTools(next: Array<string | number>) {
  if (!config.value) return
  config.value.agent.enabled_tools = next.map(item => String(item))
}

function updateEnabledClientActions(next: Array<string | number>) {
  if (!config.value) return
  config.value.agent.enabled_client_actions = next.map(item => String(item))
}

function updateDomAllowedActions(next: Array<string | number>) {
  if (!config.value) return
  config.value.agent.dom_allowed_actions = next.map(item => String(item))
}

function selectCurrentWhitelist() {
  if (!config.value) return
  if (whitelistView.value === 'tools') {
    config.value.agent.enabled_tools = [...ALL_TOOL_NAMES]
    return
  }
  if (whitelistView.value === 'actions') {
    config.value.agent.enabled_client_actions = [...ALL_CLIENT_ACTION_NAMES]
    return
  }
  config.value.agent.dom_allowed_actions = [...ALL_DOM_ACTION_NAMES]
}

function clearCurrentWhitelist() {
  if (!config.value) return
  if (whitelistView.value === 'tools') {
    config.value.agent.enabled_tools = []
    return
  }
  if (whitelistView.value === 'actions') {
    config.value.agent.enabled_client_actions = []
    return
  }
  config.value.agent.dom_allowed_actions = []
}
</script>

<template>
  <div class="admin-settings-panel admin-settings-panel--wide">
    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-agent-card-title">
            <span>能力开关与护栏</span>
            <AdminInfoTip
              text="所有内置工具均为只读且强制脱敏，仅查询已发布且公开可见的站内数据，严禁读取草稿、隐藏内容或用户手机号/邮箱/IP。单工具 3 秒硬超时，一次提问全链路仅消耗 1 次动作级额度。"
              :max-width="340"
            />
          </span>
        </template>

        <template #header-extra>
          <div class="ai-agent-steps-inline">
            <span class="ai-agent-steps-label">最大工具调用轮数</span>
            <AdminInfoTip text="工具循环最大调用轮数（1–5，默认 3），防止模型无限循环调用。" />
            <NInputNumber
              v-model:value="config.agent.max_tool_steps"
              size="small"
              class="admin-field--number ai-agent-steps-input"
              data-role="agent-max-tool-steps"
              :min="1"
              :max="5"
            />
          </div>
        </template>

        <div class="ai-agent-switch-grid">
          <div class="ai-agent-switch-tile">
            <div class="ai-agent-switch-tile__meta">
              <span class="ai-agent-switch-tile__label">站内导览</span>
              <AdminInfoTip text="eino Graph 有界工具循环，按需调用已勾选的只读工具检索站内公开内容。" />
            </div>
            <NSwitch
              v-model:value="config.agent.explore_enabled"
              data-agent-switch="explore_enabled"
            />
          </div>

          <div class="ai-agent-switch-tile">
            <div class="ai-agent-switch-tile__meta">
              <span class="ai-agent-switch-tile__label">阅读页伴读</span>
              <AdminInfoTip text="基于当前文章上下文伴读与划词解惑，内置只读文章边界与防提示词注入护栏。" />
            </div>
            <NSwitch
              v-model:value="config.agent.companion_enabled"
              data-agent-switch="companion_enabled"
            />
          </div>

          <div class="ai-agent-switch-tile">
            <div class="ai-agent-switch-tile__meta">
              <span class="ai-agent-switch-tile__label">站点客服 FAQ</span>
              <AdminInfoTip text="命中客服意图时注入下方维护的站点 FAQ 知识文本，不触发额外工具检索。" />
            </div>
            <NSwitch
              v-model:value="config.agent.faq_enabled"
              data-agent-switch="faq_enabled"
            />
          </div>

          <div class="ai-agent-switch-tile">
            <div class="ai-agent-switch-tile__meta">
              <span class="ai-agent-switch-tile__label">前端动作控制</span>
              <AdminInfoTip text="允许调用白名单前端动作：跳页、滚章节、切主题等无副作用动作自动执行；写操作由前后端双重强制走确认卡片，绝不静默执行。" />
            </div>
            <NSwitch
              v-model:value="config.agent.client_actions_enabled"
              data-agent-switch="client_actions_enabled"
            />
          </div>
        </div>

        <div class="ai-agent-dom-section">
          <div class="ai-agent-dom-head">
            <div class="ai-agent-dom-title-group">
              <span class="ai-agent-dom-title">页面 DOM 操控权限范围</span>
              <AdminInfoTip
                text="仅读者站生效且严禁匿名游客。仅站长模式：读/筛选自动执行，写操作与高危按钮经后端反查快照强制弹出确认卡；已登录用户模式：普通用户仅允许只读导览、筛选与安全预填，所有提交/发布/删除/账号设置按钮物理隐身且后端双重拒绝。"
                :max-width="340"
              />
            </div>
            <NSelect
              v-model:value="config.agent.dom_agent_scope"
              size="small"
              class="admin-field--select ai-agent-dom-scope-select"
              data-role="agent-dom-scope"
              :options="DOM_AGENT_SCOPE_OPTIONS"
            />
          </div>

          <div class="ai-agent-dom-grid">
            <div class="ai-agent-dom-metric">
              <div class="ai-agent-dom-metric__label">
                <span>独立并发子池</span>
                <AdminInfoTip text="同时运行的页面 DOM 操控任务上限（1–50，默认 5）。与普通对话并发池物理隔离，慢 DOM 任务绝不拖垮常规问答。" />
              </div>
              <NInputNumber
                v-model:value="config.agent.dom_max_concurrent_runs"
                size="small"
                class="admin-field--number"
                data-role="agent-dom-max-concurrent"
                :disabled="isDomDisabled"
                :min="1"
                :max="50"
              />
            </div>

            <div class="ai-agent-dom-metric">
              <div class="ai-agent-dom-metric__label">
                <span>站长最大步数</span>
                <AdminInfoTip text="站长单次页面操作允许的最大单步串行轮数（1–12，默认 8）。" />
              </div>
              <NInputNumber
                v-model:value="config.agent.dom_admin_max_steps"
                size="small"
                class="admin-field--number"
                data-role="agent-dom-admin-max-steps"
                :disabled="isDomDisabled"
                :min="1"
                :max="12"
              />
            </div>

            <div class="ai-agent-dom-metric">
              <div class="ai-agent-dom-metric__label">
                <span>普通用户最大步数</span>
                <AdminInfoTip text="已登录普通用户单次页面只读导览允许的最大步数（1–6，默认 4）。" />
              </div>
              <NInputNumber
                v-model:value="config.agent.dom_user_max_steps"
                size="small"
                class="admin-field--number"
                data-role="agent-dom-user-max-steps"
                :disabled="isDomDisabled"
                :min="1"
                :max="6"
              />
            </div>

            <div class="ai-agent-dom-metric">
              <div class="ai-agent-dom-metric__label">
                <span>普通用户每日上限</span>
                <AdminInfoTip text="普通用户每自然日独立的页面操作任务上限（默认 5，填 0 表示不限；站长恒豁免）。" />
              </div>
              <NInputNumber
                v-model:value="config.agent.dom_daily_user_limit"
                size="small"
                class="admin-field--number"
                data-role="agent-dom-daily-user-limit"
                :disabled="isDomDisabled"
                :min="0"
                :max="9999"
              />
            </div>
          </div>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-agent-card-title">
            <span>工具与动作白名单</span>
            <AdminInfoTip
              text="只读工具仅在「站内导览」分支按字典序挂载；前端动作需开启上方「前端动作控制」总开关后生效，写操作强制经确认卡片触发。"
              :max-width="320"
            />
          </span>
        </template>

        <template #header-extra>
          <div class="flex items-center gap-1">
            <NButton
              size="tiny"
              quaternary
              data-role="agent-whitelist-select-all"
              @click="selectCurrentWhitelist"
            >
              全选
            </NButton>
            <NButton
              size="tiny"
              quaternary
              data-role="agent-whitelist-clear"
              @click="clearCurrentWhitelist"
            >
              清空
            </NButton>
          </div>
        </template>

        <div class="ai-agent-whitelist-bar">
          <div class="ai-agent-segmented" role="tablist" aria-label="白名单类别">
            <button
              type="button"
              role="tab"
              class="ai-agent-segmented__btn"
              :class="{ 'is-active': whitelistView === 'tools' }"
              :aria-selected="whitelistView === 'tools' ? 'true' : 'false'"
              data-role="agent-whitelist-tab-tools"
              @click="whitelistView = 'tools'"
            >
              <span>只读工具</span>
              <span class="ai-agent-segmented__count">
                {{ config.agent.enabled_tools.length }}/{{ ALL_TOOL_NAMES.length }}
              </span>
            </button>
            <button
              type="button"
              role="tab"
              class="ai-agent-segmented__btn"
              :class="{ 'is-active': whitelistView === 'actions' }"
              :aria-selected="whitelistView === 'actions' ? 'true' : 'false'"
              data-role="agent-whitelist-tab-actions"
              @click="whitelistView = 'actions'"
            >
              <span>前端动作</span>
              <span class="ai-agent-segmented__count">
                {{ config.agent.enabled_client_actions.length }}/{{ ALL_CLIENT_ACTION_NAMES.length }}
              </span>
            </button>
            <button
              type="button"
              role="tab"
              class="ai-agent-segmented__btn"
              :class="{ 'is-active': whitelistView === 'dom' }"
              :aria-selected="whitelistView === 'dom' ? 'true' : 'false'"
              data-role="agent-whitelist-tab-dom"
              @click="whitelistView = 'dom'"
            >
              <span>页面操作能力</span>
              <span class="ai-agent-segmented__count">
                {{ config.agent.dom_allowed_actions.length }}/{{ ALL_DOM_ACTION_NAMES.length }}
              </span>
            </button>
          </div>

          <NTag
            v-if="whitelistView === 'actions' && !config.agent.client_actions_enabled"
            size="small"
            type="warning"
            :bordered="false"
          >
            前端动作控制总开关已关闭，当前勾选暂不生效
          </NTag>
          <NTag
            v-else-if="whitelistView === 'dom' && isDomDisabled"
            size="small"
            type="warning"
            :bordered="false"
          >
            页面 DOM 操控权限范围已关闭，当前勾选暂不生效
          </NTag>
        </div>

        <div v-show="whitelistView === 'tools'">
          <NCheckboxGroup
            :value="config.agent.enabled_tools"
            data-role="agent-enabled-tools"
            @update:value="updateEnabledTools"
          >
            <div class="ai-agent-checklist-grid">
              <div
                v-for="tool in AGENT_TOOL_ITEMS"
                :key="tool.name"
                class="ai-agent-check-tile"
              >
                <div class="ai-agent-check-tile__left">
                  <NCheckbox :value="tool.name" :data-tool-checkbox="tool.name">
                    <span class="ai-agent-check-tile__label">{{ tool.label }}</span>
                  </NCheckbox>
                  <AdminInfoTip :text="tool.desc" />
                </div>
                <NTag size="small" :bordered="false" class="ai-agent-code-tag">
                  {{ tool.name }}
                </NTag>
              </div>
            </div>
          </NCheckboxGroup>
        </div>

        <div v-show="whitelistView === 'actions'">
          <NCheckboxGroup
            :value="config.agent.enabled_client_actions"
            :disabled="!config.agent.client_actions_enabled"
            data-role="agent-enabled-client-actions"
            @update:value="updateEnabledClientActions"
          >
            <div class="ai-agent-checklist-grid">
              <div
                v-for="action in AGENT_CLIENT_ACTION_ITEMS"
                :key="action.name"
                class="ai-agent-check-tile"
                :class="{ 'is-disabled': !config.agent.client_actions_enabled }"
              >
                <div class="ai-agent-check-tile__left">
                  <NCheckbox :value="action.name" :data-client-action-checkbox="action.name">
                    <span class="ai-agent-check-tile__label">{{ action.label }}</span>
                  </NCheckbox>
                  <AdminInfoTip :text="action.desc" />
                </div>
                <div class="ai-agent-check-tile__tags">
                  <NTag
                    size="small"
                    :type="action.requiresConfirm ? 'warning' : 'info'"
                    :bordered="false"
                  >
                    {{ action.tier }}
                  </NTag>
                  <NTag size="small" :bordered="false" class="ai-agent-code-tag">
                    {{ action.name }}
                  </NTag>
                </div>
              </div>
            </div>
          </NCheckboxGroup>
        </div>
        <div v-show="whitelistView === 'dom'">
          <NCheckboxGroup
            :value="config.agent.dom_allowed_actions"
            :disabled="isDomDisabled"
            data-role="agent-dom-allowed-actions"
            @update:value="updateDomAllowedActions"
          >
            <div class="ai-agent-checklist-grid">
              <div
                v-for="item in DOM_ALLOWED_ACTION_ITEMS"
                :key="item.name"
                class="ai-agent-check-tile"
                :class="{ 'is-disabled': isDomDisabled }"
              >
                <div class="ai-agent-check-tile__left">
                  <NCheckbox :value="item.name" :data-dom-action-checkbox="item.name">
                    <span class="ai-agent-check-tile__label">{{ item.label }}</span>
                  </NCheckbox>
                  <AdminInfoTip :text="item.desc" />
                </div>
                <div class="ai-agent-check-tile__tags">
                  <NTag
                    size="small"
                    :type="item.tagType"
                    :bordered="false"
                  >
                    {{ item.tier }}
                  </NTag>
                  <NTag size="small" :bordered="false" class="ai-agent-code-tag">
                    {{ item.name }}
                  </NTag>
                </div>
              </div>
            </div>
          </NCheckboxGroup>
          <p class="ai-agent-dom-redline">
            绝对红线（不可放开）：个人中心账号设置（/studio/settings）仅允许只读访问与分栏指引，禁止修改任何个人资料/密码/手机/邮箱/隐私；同时永久禁止退出登录、下线设备、批量取关与批量删除。
          </p>
        </div>
      </NCard>

      <NCard class="admin-card mb-4" size="small">
        <template #header>
          <span class="ai-agent-card-title">
            <span>站点客服 FAQ</span>
            <AdminInfoTip
              text="维护投稿规范、审核时长、账号绑定/申诉流程、Markdown/公式用法等站点说明（最多 8000 字）；命中客服意图时注入稳定前缀，不触发额外工具检索。"
              :max-width="340"
            />
          </span>
        </template>

        <NInput
          v-model:value="config.agent.site_faq"
          type="textarea"
          class="admin-field--long ai-agent-faq-full"
          data-role="agent-site-faq"
          :rows="7"
          :maxlength="8000"
          show-count
          placeholder="例如：1. 如何投稿：在顶部点击「写文章」进入写作工作台，保存草稿或点击发布提交审核…"
        />
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存智能体与工具配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>

<style scoped>
.ai-agent-card-title {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.ai-agent-steps-inline {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.ai-agent-steps-label {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  white-space: nowrap;
}

.ai-agent-steps-input {
  width: 5.75rem;
  max-width: 5.75rem;
}

.ai-agent-switch-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.625rem;
}

@media (min-width: 640px) {
  .ai-agent-switch-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ai-agent-switch-tile {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.625rem 0.875rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
  background: var(--color-surface);
}

.ai-agent-switch-tile__meta {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 0.375rem;
}

.ai-agent-switch-tile__label {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 500;
}

.ai-agent-dom-section {
  margin-top: 0.875rem;
  padding-top: 0.875rem;
  border-top: 1px solid var(--color-line-faint);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.ai-agent-dom-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.625rem;
}

.ai-agent-dom-title-group {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.ai-agent-dom-title {
  color: var(--color-ink);
  font-size: 0.875rem;
  font-weight: 600;
}

.ai-agent-dom-scope-select {
  width: 22rem;
  max-width: 100%;
}

.ai-agent-dom-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.625rem;
}

@media (min-width: 768px) {
  .ai-agent-dom-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

.ai-agent-dom-metric {
  display: flex;
  flex-direction: column;
  gap: 0.375rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
}

.ai-agent-dom-metric__label {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  font-weight: 500;
}

.ai-agent-whitelist-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.75rem;
}

.ai-agent-segmented {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.1875rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-sm);
  background: var(--color-bg-subtle);
}

.ai-agent-segmented__btn {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.3125rem 0.75rem;
  border: 0;
  border-radius: calc(var(--radius-sm) - 2px);
  background: transparent;
  color: var(--color-ink-muted);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  transition:
    background-color var(--motion-fast) var(--motion-ease),
    color var(--motion-fast) var(--motion-ease),
    transform var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .ai-agent-segmented__btn:hover:not(.is-active) {
    color: var(--color-ink);
  }
}

.ai-agent-segmented__btn:active {
  transform: scale(0.97);
}

.ai-agent-segmented__btn.is-active {
  background: var(--color-surface-raised);
  color: var(--color-ink);
  font-weight: 600;
  box-shadow: var(--shadow-card);
}

.ai-agent-segmented__count {
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
}

.ai-agent-segmented__btn.is-active .ai-agent-segmented__count {
  color: var(--color-ink-muted);
}

.ai-agent-checklist-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.5rem 0.75rem;
}

@media (min-width: 768px) {
  .ai-agent-checklist-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ai-agent-check-tile {
  display: flex;
  min-width: 0;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
}

.ai-agent-check-tile.is-disabled {
  background: var(--color-bg-subtle);
}

.ai-agent-check-tile__left {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 0.25rem;
}

.ai-agent-check-tile__label {
  font-size: 0.8125rem;
  font-weight: 500;
  white-space: nowrap;
}

.ai-agent-check-tile__tags {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 0.375rem;
}

.ai-agent-code-tag {
  flex: none;
  font-family: var(--font-mono);
}

.ai-agent-dom-redline {
  margin: 0.625rem 0 0;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.5;
}

.ai-agent-faq-full {
  width: 100%;
  max-width: none;
}

@media (prefers-reduced-motion: reduce) {
  .ai-agent-segmented__btn {
    transition-duration: 0ms;
  }

  .ai-agent-segmented__btn:active {
    transform: none;
  }
}
</style>
