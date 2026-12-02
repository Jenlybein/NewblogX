<script setup lang="ts">
/**
 * 站点数据概览：每张卡各自回答一个问题，不重复堆叠近 7 日指标。
 *
 * 所有时间边界由后端按东八区切；方法论与口径解释收进圆圈 `i` 提示中，
 * 首屏数字加载前以 `null` 交给 MetricCard 显示 `—`，避免 0 与加载态混淆。
 */
import { computed, onMounted, ref } from 'vue'
import { NAlert, NButton, NCard, NRadioButton, NRadioGroup, NSpace, NTag, useMessage } from 'naive-ui'
import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import AdminTrendChart from '~/components/admin/TrendChart.vue'
import MetricCard from '~/components/media/MetricCard.vue'
import { isAuthLikeError } from '~/services/http/errors'
import {
  getAIUsage,
  getArticleReviewTasks,
  getArticleYearData,
  getDashboardSum,
  getDataOverview,
  getGrowthData,
  getLogs,
  searchAdminArticles,
  type DataRange,
} from '~/services/admin'
import type { ActionAuditRecord, AIUsageResponseData, DateCountItem, GrowthDataResponseData, OverviewData } from '~/types/api'
import { formatDateTime, formatNumber } from '~/utils/format'
import { shortTokens } from '~/utils/aiTokens'

interface NullableSum {
  flow_count: number | null
  user_count: number | null
  article_count: number | null
  message_count: number | null
  comment_count: number | null
  new_login_count: number | null
  new_sign_count: number | null
}

const message = useMessage()
const loading = ref(false)

/** 两个"是否读到"的开关：空站提示必须建立在这上面，而不是把 0 当空。 */
const sumLoaded = ref(false)
const sumFailed = ref(false)

const RANGE_OPTIONS: { value: DataRange; label: string; note: string }[] = [
  { value: 'today', label: '今日', note: '今天 0 点（东八区）到现在' },
  { value: 'week', label: '本周', note: '本周一 0 点到现在' },
  { value: 'month', label: '本月', note: '本月 1 日 0 点到现在' },
  { value: 'year', label: '今年', note: '今年 1 月 1 日 0 点到现在' },
]

const TREND_RANGES: { value: DataRange; label: string; note: string }[] = [
  { value: 'week', label: '近 7 天', note: '含今天在内往前 7 天（东八区）' },
  { value: 'month', label: '近 30 天', note: '含今天在内往前 30 天（东八区）' },
  { value: 'year', label: '近 12 个月', note: '含本月在内往前 12 个自然月，按月出点' },
]

function noteOf(range: DataRange) {
  return RANGE_OPTIONS.find(item => item.value === range)?.note ?? ''
}

function trendNoteOf(range: DataRange) {
  return TREND_RANGES.find(item => item.value === range)?.note ?? ''
}

const sum = ref<NullableSum>({
  flow_count: null,
  user_count: null,
  article_count: null,
  message_count: null,
  comment_count: null,
  new_login_count: null,
  new_sign_count: null,
})

const trendRange = ref<DataRange>('week')
const trendType = ref<1 | 2 | 3>(1)
const trend = ref<GrowthDataResponseData>({ growth_rate: 0, growth_num: 0, date_count_list: [], range: 'week' })

const TREND_TABS: { value: 1 | 2 | 3; label: string }[] = [
  { value: 1, label: '访问量' },
  { value: 2, label: '发文量' },
  { value: 3, label: '注册量' },
]

const weekVisits = ref<number | null>(null)
const overview = ref<OverviewData>({ range: 'week', range_start: '', range_end: '', visits: 0, visits_days: 0, new_users: 0, new_articles: 0 })
const yearArticles = ref<DateCountItem[]>([])
const pendingReviewTotal = ref<number | null>(null)
const recentActions = ref<ActionAuditRecord[]>([])
const topArticles = ref<{ id: string; title: string; view_count: number }[]>([])

const aiRange = ref<DataRange>('week')
const aiUsage = ref<AIUsageResponseData>({
  available: false,
  range: 'week',
  granularity: 'day',
  prompt_tokens: 0,
  completion_tokens: 0,
  total_tokens: 0,
  cached_tokens: 0,
  calls: 0,
  failures: 0,
  points: [],
})

const aiIsZero = computed(() => aiUsage.value.available && aiUsage.value.calls === 0)

const aiPoints = computed<DateCountItem[]>(() =>
  (aiUsage.value.points ?? []).map(point => ({ date: point.label, count: point.total_tokens })))

function sumOf(points: DateCountItem[]) {
  return points.reduce((total, point) => total + point.count, 0)
}

const yearTotal = computed(() => sumOf(yearArticles.value))

const showVisitRetentionTip = computed(
  () => trendType.value === 1 && (trendRange.value === 'month' || trendRange.value === 'year'),
)

const headline = computed(() => {
  if (loading.value) return '正在汇总站点数据…'
  const visits = weekVisits.value ?? overview.value.visits
  return `最近 7 天，站点有 ${formatNumber(visits)} 次访问、${overview.value.new_articles} 篇新文章、${overview.value.new_users} 位新注册。`
})

const topMax = computed(() => Math.max(...topArticles.value.map(item => item.view_count), 1))

function topBarRatio(viewCount: number) {
  return Math.max(0.04, Math.min(1, viewCount / topMax.value))
}

let trendSeq = 0
let aiSeq = 0

async function loadTrend() {
  const seq = ++trendSeq
  try {
    const next = await getGrowthData(trendType.value, trendRange.value)
    if (seq !== trendSeq) return
    trend.value = next
    if (trendType.value === 1 && trendRange.value === 'week') {
      weekVisits.value = sumOf(next.date_count_list)
    }
  } catch {
    if (seq !== trendSeq) return
    message.error('趋势数据加载失败')
  }
}

async function loadAIUsage() {
  const seq = ++aiSeq
  try {
    const next = await getAIUsage(aiRange.value)
    if (seq !== aiSeq) return
    aiUsage.value = next
  } catch {
    if (seq !== aiSeq) return
    message.error('AI 用量加载失败')
  }
}

async function refresh() {
  loading.value = true
  // 主趋势图默认就是 (1, 'week') 时直接复用同一份请求，避免首屏重复打两次相同接口。
  const needSeparateTrend = trendType.value !== 1 || trendRange.value !== 'week'

  const [
    sumResult,
    overviewResult,
    flowWeekResult,
    yearResult,
    reviewResult,
    actionResult,
    topResult,
    aiResult,
    extraTrendResult,
  ] = await Promise.allSettled([
    getDashboardSum('week'),
    getDataOverview('week'),
    getGrowthData(1, 'week'),
    getArticleYearData(),
    getArticleReviewTasks({ page: 1, limit: 5, status: 'pending' }),
    getLogs('action', { page: 1, limit: 5 }),
    searchAdminArticles({ page: 1, limit: 5, status: 3, sort: 6 }),
    getAIUsage(aiRange.value),
    needSeparateTrend ? getGrowthData(trendType.value, trendRange.value) : Promise.resolve(null),
  ])

  if (sumResult.status === 'fulfilled') {
    sum.value = {
      flow_count: sumResult.value.flow_count,
      user_count: sumResult.value.user_count,
      article_count: sumResult.value.article_count,
      message_count: sumResult.value.message_count,
      comment_count: sumResult.value.comment_count,
      new_login_count: sumResult.value.new_login_count,
      new_sign_count: sumResult.value.new_sign_count,
    }
    sumLoaded.value = true
    sumFailed.value = false
  } else {
    sumFailed.value = true
  }

  if (sumResult.status === 'rejected' && isAuthLikeError(sumResult.reason)) {
    loading.value = false
    message.error('登录状态已过期，请重新登录')
    await navigateTo({ path: '/login', query: { redirect: '/' } })
    return
  }

  if (overviewResult.status === 'fulfilled') overview.value = overviewResult.value
  if (flowWeekResult.status === 'fulfilled') {
    weekVisits.value = sumOf(flowWeekResult.value.date_count_list)
    if (!needSeparateTrend) {
      trend.value = flowWeekResult.value
    }
  }
  if (needSeparateTrend && extraTrendResult.status === 'fulfilled' && extraTrendResult.value) {
    trend.value = extraTrendResult.value
  }
  if (yearResult.status === 'fulfilled') yearArticles.value = yearResult.value.date_count_list
  if (reviewResult.status === 'fulfilled') {
    const raw = reviewResult.value
    pendingReviewTotal.value = typeof raw.count === 'number' ? raw.count : raw.list.length
  }
  if (actionResult.status === 'fulfilled') recentActions.value = actionResult.value.list.slice(0, 5)
  if (topResult.status === 'fulfilled') {
    topArticles.value = (topResult.value.list ?? [])
      .map(item => ({ id: String(item.id), title: item.title ?? '', view_count: item.view_count ?? 0 }))
      .sort((a, b) => b.view_count - a.view_count)
      .slice(0, 5)
  }
  if (aiResult.status === 'fulfilled') aiUsage.value = aiResult.value

  const settledList = [
    sumResult,
    overviewResult,
    flowWeekResult,
    yearResult,
    reviewResult,
    actionResult,
    topResult,
    aiResult,
    ...(needSeparateTrend ? [extraTrendResult] : []),
  ]
  if (settledList.some(r => r.status === 'rejected')) {
    message.warning('部分数据暂时无法加载')
  }
  loading.value = false
}

async function onTrendRangeChange(value: DataRange) {
  trendRange.value = value
  await loadTrend()
}

async function onTrendTypeChange(value: 1 | 2 | 3) {
  trendType.value = value
  await loadTrend()
}

async function onAIUsageRangeChange(value: DataRange) {
  aiRange.value = value
  await loadAIUsage()
}

onMounted(refresh)
</script>

<template>
  <NSpace vertical :size="16">
    <div class="admin-overview">
      <!-- ① 报头：一句话结论 + 口径说明 (i) + 同步状态 -->
      <section class="admin-overview__masthead" data-role="admin-masthead">
        <div class="admin-overview__headline-row">
          <p class="admin-overview__headline tabular-nums">{{ headline }}</p>
          <AdminInfoTip
            label="统计口径说明"
            text="访问量按东八区自然日 + IP/UA 去重，已过滤爬虫；文章与用户为累计值，不随下方趋势时间窗变化。"
          />
        </div>
        <NTag :type="loading ? 'default' : sumFailed ? 'warning' : 'success'" size="small" round>
          {{ loading ? '读取中' : sumFailed ? '汇总读取失败' : '数据已同步' }}
        </NTag>
      </section>

      <!-- ② 四个核心 KPI -->
      <section class="metric-strip" data-role="admin-metrics">
        <MetricCard label="累计访问" :value="sum.flow_count" suffix="次" />
        <MetricCard label="近 7 日访问" :value="weekVisits" suffix="次" />
        <MetricCard
          label="用户总数"
          :value="sum.user_count"
          suffix="人"
          :hint="sumLoaded && sum.new_sign_count !== null ? `近 7 天新增 ${sum.new_sign_count}` : ''"
        />
        <MetricCard
          label="文章总数"
          :value="sum.article_count"
          suffix="篇"
          :hint="sumLoaded && sum.comment_count !== null ? `评论 ${sum.comment_count}` : ''"
        />
      </section>

      <!-- ③ 主趋势图：可切时间窗与指标 -->
      <NCard class="admin-card admin-overview__trend" data-role="admin-trend">
        <template #header>
          <div class="admin-overview__card-head">
            <div class="admin-overview__title-group">
              <div class="admin-overview__title-line">
                <h2 class="admin-overview__card-title">趋势</h2>
                <AdminInfoTip
                  v-if="showVisitRetentionTip"
                  label="访问量保留窗口说明"
                  text="访问量只保留最近 30 天，更早的日期按 0 显示。"
                />
              </div>
              <p class="admin-overview__subnote">{{ trendNoteOf(trendRange) }}</p>
            </div>
            <div class="admin-overview__controls">
              <NRadioGroup :value="trendType" size="small" @update:value="(v: number) => onTrendTypeChange(v as 1 | 2 | 3)">
                <NRadioButton v-for="tab in TREND_TABS" :key="tab.value" :value="tab.value">{{ tab.label }}</NRadioButton>
              </NRadioGroup>
              <NRadioGroup :value="trendRange" size="small" @update:value="(v: string) => onTrendRangeChange(v as DataRange)">
                <NRadioButton v-for="opt in TREND_RANGES" :key="opt.value" :value="opt.value">{{ opt.label }}</NRadioButton>
              </NRadioGroup>
            </div>
          </div>
        </template>

        <ClientOnly>
          <AdminTrendChart :points="trend.date_count_list" label="趋势" :height="240" />
          <template #fallback>
            <div class="admin-empty">图表加载中…</div>
          </template>
        </ClientOnly>
      </NCard>

      <div class="admin-overview__grid">
        <!-- ④ 内容 Top 5 -->
        <NCard class="admin-card" data-role="admin-top-card">
          <template #header>
            <div class="admin-overview__card-head">
              <h2 class="admin-overview__card-title">内容 Top 5</h2>
              <span class="admin-overview__card-note">按累计阅读</span>
            </div>
          </template>
          <ol v-if="topArticles.length" class="admin-overview__rank-list" data-role="admin-top-articles">
            <li v-for="(item, index) in topArticles" :key="item.id" class="admin-overview__rank-row">
              <span class="admin-overview__rank">{{ index + 1 }}</span>
              <div class="admin-overview__rank-body">
                <div class="admin-overview__rank-head">
                  <NuxtLink :to="`/articles?id=${item.id}`" class="admin-overview__rank-title">{{ item.title }}</NuxtLink>
                  <span class="admin-overview__rank-meta">{{ formatNumber(item.view_count) }} 阅读</span>
                </div>
                <span class="admin-overview__bar" aria-hidden="true">
                  <span class="admin-overview__bar-fill" :style="{ transform: `scaleX(${topBarRatio(item.view_count)})` }" />
                </span>
              </div>
            </li>
          </ol>
          <div v-else class="admin-empty">
            {{ sumLoaded && (sum.article_count ?? 0) > 0 ? '取不到阅读排行，搜索索引可能还没同步' : '还没有已发布文章' }}
          </div>
        </NCard>

        <!-- ⑤ 最近管理动作 -->
        <NCard class="admin-card" data-role="admin-recent-card">
          <template #header>
            <div class="admin-overview__card-head">
              <h2 class="admin-overview__card-title">最近管理动作</h2>
              <NuxtLink to="/logs?kind=action" class="admin-overview__card-link">审计日志</NuxtLink>
            </div>
          </template>
          <ul v-if="recentActions.length" class="admin-overview__list" data-role="admin-recent-actions">
            <li v-for="item in recentActions" :key="item.event_id" class="admin-overview__row">
              <span class="admin-overview__row-main">{{ item.action_name || item.path }}</span>
              <span class="admin-overview__row-meta">{{ formatDateTime(item.ts) }}</span>
            </li>
          </ul>
          <div v-else class="admin-empty">暂无管理动作</div>
        </NCard>

        <!-- ⑥ 近 12 个月发文 -->
        <NCard class="admin-card">
          <template #header>
            <div class="admin-overview__card-head">
              <h2 class="admin-overview__card-title">近 12 个月发文</h2>
              <span class="admin-overview__card-note">{{ yearTotal }} 篇</span>
            </div>
          </template>
          <ClientOnly>
            <AdminTrendChart :points="yearArticles" label="近 12 个月发文" :height="180" />
            <template #fallback><div class="admin-empty" /></template>
          </ClientOnly>
        </NCard>

        <!-- ⑦ 系统与待处理：聚焦可执行待办与系统状态，不再重复 7 日指标 -->
        <NCard class="admin-card">
          <template #header>
            <div class="admin-overview__card-head">
              <h2 class="admin-overview__card-title">系统与待处理</h2>
              <NTag
                data-role="admin-health-tag"
                :type="loading ? 'default' : sumFailed ? 'warning' : 'success'"
                size="small"
              >
                {{ loading ? '读取中' : sumFailed ? '汇总异常' : '运行正常' }}
              </NTag>
            </div>
          </template>
          <dl class="admin-overview__facts" data-role="admin-health">
            <div class="admin-overview__fact">
              <dt>待审核稿件</dt>
              <dd>
                <NuxtLink to="/review/article">
                  {{ pendingReviewTotal !== null ? formatNumber(pendingReviewTotal) : '—' }}<small>篇</small>
                </NuxtLink>
              </dd>
            </div>
            <div class="admin-overview__fact">
              <dt>累计评论</dt>
              <dd>
                <NuxtLink to="/articles/comments">
                  {{ sum.comment_count !== null ? formatNumber(sum.comment_count) : '—' }}<small>条</small>
                </NuxtLink>
              </dd>
            </div>
            <div class="admin-overview__fact">
              <dt>站内私信</dt>
              <dd>
                {{ sum.message_count !== null ? formatNumber(sum.message_count) : '—' }}<small>条</small>
              </dd>
            </div>
            <div class="admin-overview__fact">
              <dt>AI 日志采集</dt>
              <dd>
                <NuxtLink to="/logs?kind=ai" class="admin-overview__fact-status">
                  {{ aiUsage.available ? '正常' : '未启用' }}
                </NuxtLink>
              </dd>
            </div>
          </dl>
        </NCard>
      </div>

      <!-- ⑧ AI 用量：零值时折叠成一行 -->
      <NCard class="admin-card" data-role="admin-ai-usage">
        <template #header>
          <div class="admin-overview__card-head">
            <div class="admin-overview__title-line">
              <h2 class="admin-overview__card-title">AI 用量</h2>
              <AdminInfoTip
                label="AI 调用计次说明"
                text="调用次数按每次模型请求计次；长文评分会分块多次调用，单篇文章可能产生多次请求。"
              />
            </div>
            <NRadioGroup :value="aiRange" size="small" @update:value="(v: string) => onAIUsageRangeChange(v as DataRange)">
              <NRadioButton v-for="opt in RANGE_OPTIONS" :key="opt.value" :value="opt.value">{{ opt.label }}</NRadioButton>
            </NRadioGroup>
          </div>
        </template>

        <p v-if="!aiUsage.available" class="admin-hint" data-role="admin-ai-unavailable">
          日志库未启用，暂无 AI 用量数据。
        </p>
        <p v-else-if="aiIsZero" class="admin-hint" data-role="admin-ai-zero">
          {{ noteOf(aiRange) }}没有 AI 调用。
        </p>
        <div v-else>
          <div class="metric-strip mb-3">
            <MetricCard
              label="总 token"
              :value="aiUsage.total_tokens"
              :hint="`提示 ${shortTokens(aiUsage.prompt_tokens)} · 缓存 ${shortTokens(aiUsage.cached_tokens)} · 补全 ${shortTokens(aiUsage.completion_tokens)}`"
            />
            <MetricCard label="调用次数" :value="aiUsage.calls" />
            <MetricCard label="失败次数" :value="aiUsage.failures" />
          </div>
          <ClientOnly>
            <AdminTrendChart :points="aiPoints" label="AI token" :height="160" />
            <template #fallback><div class="admin-empty" /></template>
          </ClientOnly>
        </div>
      </NCard>
    </div>

    <NAlert
      v-if="sumLoaded && !loading && !sum.user_count && !sum.article_count"
      type="info"
      :bordered="false"
      data-role="admin-empty-site"
    >
      站点还没有内容。先去发布第一篇文章，这里的数字才会有意义。
    </NAlert>
    <NAlert v-else-if="sumFailed && !loading" type="warning" :bordered="false" data-role="admin-sum-failed">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span>站点汇总这次没读到，上面的累计数字可能不准确；可以点击重试。</span>
        <NButton quaternary size="tiny" :loading="loading" @click="refresh">重试</NButton>
      </div>
    </NAlert>
  </NSpace>
</template>

<style scoped>
.admin-overview {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.admin-overview__masthead {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1.25rem;
  padding: 0.9375rem 1.25rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.admin-overview__headline-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
  flex: 1;
}

.admin-overview__headline {
  margin: 0;
  color: var(--color-ink);
  font-family: var(--font-title);
  font-size: clamp(1.0625rem, 1.9vw, 1.375rem);
  font-weight: 600;
  letter-spacing: -0.02em;
  line-height: 1.35;
}

.admin-overview__trend :deep(.n-card-header) {
  padding-bottom: 0.75rem;
}

/* 卡片内部图表不再叠第二层边框，保持清爽留白。 */
.admin-overview :deep(.admin-chart) {
  border: 0;
  padding: 0;
  border-radius: 0;
  background: transparent;
}

.admin-overview__card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem 1rem;
}

.admin-overview__title-group {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.admin-overview__title-line {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.admin-overview__subnote {
  margin: 0;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
  line-height: 1.4;
}

.admin-overview__card-title {
  margin: 0;
  color: var(--color-ink);
  font-family: var(--font-title);
  font-size: 1rem;
  font-weight: 600;
  letter-spacing: -0.01em;
}

.admin-overview__card-note,
.admin-overview__card-link {
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.6875rem;
  letter-spacing: 0.06em;
  text-decoration: none;
}

@media (hover: hover) and (pointer: fine) {
  .admin-overview__card-link:hover {
    color: var(--color-link);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.admin-overview__controls {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.admin-overview__grid {
  display: grid;
  gap: 1rem;
  grid-template-columns: minmax(0, 1fr);
}

@media (min-width: 1024px) {
  .admin-overview__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.admin-overview__rank-list {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  gap: 0.625rem;
  list-style: none;
}

.admin-overview__rank-row {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
}

.admin-overview__rank {
  width: 1.25rem;
  flex: 0 0 auto;
  padding-top: 1px;
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.admin-overview__rank-body {
  min-width: 0;
  flex: 1;
}

.admin-overview__rank-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.75rem;
}

.admin-overview__rank-title {
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.875rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (hover: hover) and (pointer: fine) {
  .admin-overview__rank-title:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.admin-overview__rank-meta {
  flex: 0 0 auto;
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.6875rem;
  font-variant-numeric: tabular-nums;
}

.admin-overview__bar {
  display: block;
  height: 3px;
  margin-top: 0.375rem;
  overflow: hidden;
  border-radius: var(--radius-pill);
  background: var(--color-line-faint);
}

.admin-overview__bar-fill {
  display: block;
  width: 100%;
  height: 100%;
  border-radius: var(--radius-pill);
  background: var(--color-ink);
  transform-origin: left center;
  transition: transform var(--motion-base) var(--motion-ease);
}

@media (prefers-reduced-motion: reduce) {
  .admin-overview__bar-fill {
    transition-duration: 0ms;
  }
}

.admin-overview__list {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
}

.admin-overview__row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.875rem;
  padding: 0.5rem 0;
  border-bottom: 1px solid var(--color-line-faint);
  font-size: 0.875rem;
}

.admin-overview__row:last-child {
  border-bottom: 0;
}

.admin-overview__row-main {
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.admin-overview__row-meta {
  flex: 0 0 auto;
  color: var(--color-ink-faint);
  font-family: var(--font-mono);
  font-size: 0.6875rem;
  font-variant-numeric: tabular-nums;
}

.admin-overview__facts {
  display: grid;
  margin: 0;
  gap: 0.5rem;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.admin-overview__fact {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 0.625rem 0.75rem;
  border: 1px solid var(--color-line-faint);
  border-radius: var(--radius-md);
  background: var(--color-bg-subtle);
}

.admin-overview__fact dt {
  color: var(--color-ink-muted);
  font-size: 0.6875rem;
  line-height: 1.4;
}

.admin-overview__fact dd {
  margin: 0;
  color: var(--color-ink);
  font-family: var(--font-title);
  font-size: 1.25rem;
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.2;
}

.admin-overview__fact-status {
  font-size: 1rem;
}

@media (hover: hover) and (pointer: fine) {
  .admin-overview__fact dd a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
}

.admin-overview__fact small {
  margin-left: 0.125rem;
  color: var(--color-ink-faint);
  font-family: var(--font-sans);
  font-size: 0.6875rem;
  font-weight: 400;
}

.admin-overview :deep(.admin-empty) {
  min-height: 120px;
}
</style>
