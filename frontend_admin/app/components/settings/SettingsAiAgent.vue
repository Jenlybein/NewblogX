<script setup lang="ts">
import {
  NAlert,
  NButton,
  NCard,
  NCheckbox,
  NCheckboxGroup,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSpace,
  NSwitch,
  NTag,
} from 'naive-ui'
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
    tier: '自动执行',
    desc: '仅允许跳转到本站读者页白名单相对路径，严禁外链与后台路径',
  },
  {
    name: 'scroll_to_heading',
    label: '滚动到文章章节',
    tier: '自动执行',
    desc: '在文章阅读页平滑滚动到指定 H1–H3 章节标题并高亮',
  },
  {
    name: 'set_theme',
    label: '切换浅色/深色主题',
    tier: '自动执行',
    desc: '切换读者站界面的浅色、深色或跟随系统模式',
  },
  {
    name: 'open_modal',
    label: '打开登录弹窗',
    tier: '自动执行',
    desc: '在未登录或需要身份验证时唤起站内登录弹窗',
  },
  {
    name: 'like_article',
    label: '点赞文章',
    tier: '需卡片确认',
    desc: '在对话中生成确认卡片，用户点击确认后才提交点赞',
  },
  {
    name: 'bookmark_article',
    label: '收藏文章',
    tier: '需卡片确认',
    desc: '在对话中生成确认卡片，用户点击确认后才收藏到默认收藏夹',
  },
  {
    name: 'follow_author',
    label: '关注作者',
    tier: '需卡片确认',
    desc: '在对话中生成确认卡片，用户点击确认后才发起关注',
  },
  {
    name: 'create_draft_with_outline',
    label: '按大纲新建草稿',
    tier: '需卡片确认',
    desc: '在对话中生成确认卡片，用户确认后创建草稿并前往写作页',
  },
] as const

const ALL_CLIENT_ACTION_NAMES = AGENT_CLIENT_ACTION_ITEMS.map(item => item.name)

const DEFAULT_AGENT: AIRuntimeConfig['agent'] = {
  explore_enabled: true,
  companion_enabled: true,
  faq_enabled: true,
  client_actions_enabled: true,
  enabled_tools: [...ALL_TOOL_NAMES],
  enabled_client_actions: [...ALL_CLIENT_ACTION_NAMES],
  max_tool_steps: 3,
  site_faq: '',
}

// 归属切片 `ai.agent`：管理智能体 4 项能力开关、只读工具白名单、前端动作白名单、最大工具调用轮数与站点客服 FAQ。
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
      },
    }
  },
})

function updateEnabledTools(next: Array<string | number>) {
  if (!config.value) return
  config.value.agent.enabled_tools = next.map(item => String(item))
}

function selectAllTools() {
  if (!config.value) return
  config.value.agent.enabled_tools = [...ALL_TOOL_NAMES]
}

function clearAllTools() {
  if (!config.value) return
  config.value.agent.enabled_tools = []
}

function updateEnabledClientActions(next: Array<string | number>) {
  if (!config.value) return
  config.value.agent.enabled_client_actions = next.map(item => String(item))
}

function selectAllClientActions() {
  if (!config.value) return
  config.value.agent.enabled_client_actions = [...ALL_CLIENT_ACTION_NAMES]
}

function clearAllClientActions() {
  if (!config.value) return
  config.value.agent.enabled_client_actions = []
}
</script>

<template>
  <div class="admin-settings-panel">
    <NAlert type="info" :bordered="false" class="mb-4">
      所有内置工具均为<strong>只读且强制脱敏</strong>，仅查询已发布且公开可见的站内数据，严禁读取草稿、隐藏内容或用户手机号/邮箱/IP。
      工具循环受最大步数（1–5 轮）与单工具 3 秒硬超时保护，一次提问全链路仅消耗 1 次动作级额度。
    </NAlert>

    <NForm v-if="loaded" label-placement="top" :disabled="loading">
      <NCard class="admin-card mb-4" title="1. 智能体能力开关" size="small">
        <NSpace vertical :size="12">
          <NFormItem label="站内导览（eino Graph 有界工具循环）">
            <NSwitch
              v-model:value="config.agent.explore_enabled"
              data-agent-switch="explore_enabled"
            />
          </NFormItem>
          <NFormItem label="阅读页伴读（文章上下文与防注入边界）">
            <NSwitch
              v-model:value="config.agent.companion_enabled"
              data-agent-switch="companion_enabled"
            />
          </NFormItem>
          <NFormItem label="站点客服 FAQ（注入下方站内规则说明）">
            <NSwitch
              v-model:value="config.agent.faq_enabled"
              data-agent-switch="faq_enabled"
            />
          </NFormItem>
          <NFormItem label="前端动作控制（白名单跳页 / 滚章节 / 切主题与写操作确认卡）">
            <NSwitch
              v-model:value="config.agent.client_actions_enabled"
              data-agent-switch="client_actions_enabled"
            />
          </NFormItem>
        </NSpace>
      </NCard>

      <NCard class="admin-card mb-4" title="2. 只读工具白名单与循环护栏" size="small">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <span class="muted text-xs">
            仅在「站内导览」分支中按工具名字典序挂载已勾选的只读工具；闲聊、伴读与客服问答均不挂载探索工具。
          </span>
          <NSpace :size="8">
            <NButton size="tiny" quaternary @click="selectAllTools">全选</NButton>
            <NButton size="tiny" quaternary @click="clearAllTools">清空</NButton>
          </NSpace>
        </div>

        <NCheckboxGroup
          :value="config.agent.enabled_tools"
          data-role="agent-enabled-tools"
          @update:value="updateEnabledTools"
        >
          <div class="mb-4 flex flex-col gap-2">
            <div
              v-for="tool in AGENT_TOOL_ITEMS"
              :key="tool.name"
              class="flex flex-wrap items-start justify-between gap-2 rounded border border-[var(--border-subtle)] px-3 py-2"
            >
              <NCheckbox :value="tool.name" :data-tool-checkbox="tool.name">
                <span class="font-medium">{{ tool.label }}</span>
                <span class="muted ml-2 text-xs">{{ tool.desc }}</span>
              </NCheckbox>
              <NTag size="small" :bordered="false" class="font-mono">
                {{ tool.name }}
              </NTag>
            </div>
          </div>
        </NCheckboxGroup>

        <NFormItem label="最大工具调用轮数（1–5，默认 3）">
          <NInputNumber
            v-model:value="config.agent.max_tool_steps"
            class="admin-field--number"
            data-role="agent-max-tool-steps"
            :min="1"
            :max="5"
          />
        </NFormItem>
      </NCard>

      <NCard class="admin-card mb-4" title="3. 前端动作白名单（Client Actions）" size="small">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <span class="muted text-xs">
            开启上方「前端动作控制」总开关后生效。无副作用动作自动执行；写操作由前后端双重强制走确认卡片，绝不静默执行。
          </span>
          <NSpace :size="8">
            <NButton size="tiny" quaternary @click="selectAllClientActions">全选</NButton>
            <NButton size="tiny" quaternary @click="clearAllClientActions">清空</NButton>
          </NSpace>
        </div>

        <NCheckboxGroup
          :value="config.agent.enabled_client_actions"
          :disabled="!config.agent.client_actions_enabled"
          data-role="agent-enabled-client-actions"
          @update:value="updateEnabledClientActions"
        >
          <div class="flex flex-col gap-2">
            <div
              v-for="action in AGENT_CLIENT_ACTION_ITEMS"
              :key="action.name"
              class="flex flex-wrap items-start justify-between gap-2 rounded border border-[var(--border-subtle)] px-3 py-2"
            >
              <NCheckbox :value="action.name" :data-client-action-checkbox="action.name">
                <span class="font-medium">{{ action.label }}</span>
                <span class="muted ml-2 text-xs">{{ action.desc }}</span>
              </NCheckbox>
              <NSpace :size="6" align="center">
                <NTag
                  size="small"
                  :type="action.tier === '需卡片确认' ? 'warning' : 'info'"
                  :bordered="false"
                >
                  {{ action.tier }}
                </NTag>
                <NTag size="small" :bordered="false" class="font-mono">
                  {{ action.name }}
                </NTag>
              </NSpace>
            </div>
          </div>
        </NCheckboxGroup>
      </NCard>

      <NCard class="admin-card mb-4" title="4. 站点客服 FAQ 知识文本" size="small">
        <p class="muted mb-3 mt-0 text-xs">
          维护投稿规范、审核时长、账号绑定/申诉流程、Markdown/公式用法等站点说明（最多 8000 字）；命中客服意图时注入稳定前缀，不触发额外工具检索。
        </p>
        <NFormItem label="站点 FAQ 内容">
          <NInput
            v-model:value="config.agent.site_faq"
            type="textarea"
            class="admin-field--long"
            data-role="agent-site-faq"
            :rows="8"
            :maxlength="8000"
            show-count
            placeholder="例如：1. 如何投稿：在顶部点击「写文章」进入写作工作台，保存草稿或点击发布提交审核…"
          />
        </NFormItem>
      </NCard>

      <NButton type="primary" :loading="saving" @click="save">保存智能体与工具配置</NButton>
    </NForm>
    <div v-else class="admin-empty">{{ loading ? '配置加载中' : '配置加载失败，刷新页面重试' }}</div>
  </div>
</template>
