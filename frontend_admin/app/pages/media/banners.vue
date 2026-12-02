<script setup lang="ts">
// 轮播运营（`/media/banners`）：2 列 16:9 视觉轮播卡片画廊。
//
// 保留新增/编辑共用 BannerFormModal 的统一契约，并补齐行内显隐开关、
// 真实 16:9 封面预览与角标尺寸读数、NPagination 分页；消除尺寸解码时
// 克隆整表数组的多次重渲。
import { onMounted, ref, watch } from 'vue'
import { IconLink, IconPencil, IconTrash } from '@tabler/icons-vue'
import {
  NButton,
  NCard,
  NEmpty,
  NPagination,
  NSelect,
  NSpace,
  NSpin,
  NSwitch,
  useDialog,
  useMessage,
} from 'naive-ui'

import AdminInfoTip from '~/components/admin/AdminInfoTip.vue'
import BannerFormModal from '~/components/media/BannerFormModal.vue'
import { deleteBanners, getBanners, updateBanner } from '~/services/admin'
import type { BannerModel } from '~/types/api'
import { buildBannerCreatePayload, describeBannerCoverSize, readImageSize } from '~/utils/bannerCover'
import type { ImageSize } from '~/utils/bannerCover'
import { BANNER_SHOW_FILTER_OPTIONS, buildBannerListQuery } from '~/utils/bannerList'
import type { BannerShowFilter } from '~/utils/bannerList'
import { bannerTitleCell } from '~/utils/bannerTitle'
import { formatDateTime } from '~/utils/format'

const message = useMessage()
const dialog = useDialog()

const loadingBanners = ref(true)
const BANNER_PAGE_SIZE = 10
const bannerPage = ref(1)
const bannerShowFilter = ref<BannerShowFilter>('all')
const hasMoreBanners = ref(false)
const banners = ref<BannerModel[]>([])
const togglingId = ref('')

const editorVisible = ref(false)
const editorMode = ref<'create' | 'edit'>('create')
const editorTarget = ref<BannerModel | null>(null)

function openCreateEditor() {
  editorMode.value = 'create'
  editorTarget.value = null
  editorVisible.value = true
}

function openEditEditor(row: BannerModel) {
  editorMode.value = 'edit'
  editorTarget.value = row
  editorVisible.value = true
}

const coverSizes = ref<Record<string, ImageSize | null>>({})
const coverSizeRequests = new Map<string, Promise<ImageSize | null>>()

function coverSizeText(row: BannerModel): string {
  const url = row.cover
  if (!url || !Object.prototype.hasOwnProperty.call(coverSizes.value, url)) {
    return url ? '读取中…' : '尺寸未知'
  }
  const info = describeBannerCoverSize(coverSizes.value[url])
  return info ? info.label : '尺寸未知'
}

async function refreshBanners() {
  loadingBanners.value = true
  try {
    const data = await getBanners(buildBannerListQuery(bannerPage.value, BANNER_PAGE_SIZE, bannerShowFilter.value))
    banners.value = data.list || []
    hasMoreBanners.value = Boolean(data.has_more)
    loadCoverSizes(banners.value)
  } catch {
    message.error('轮播列表加载失败')
  } finally {
    loadingBanners.value = false
  }
}

function ensureCoverSize(url?: string | null): Promise<ImageSize | null> {
  if (!url) return Promise.resolve(null)
  if (Object.prototype.hasOwnProperty.call(coverSizes.value, url)) {
    return Promise.resolve(coverSizes.value[url] ?? null)
  }
  const pendingRequest = coverSizeRequests.get(url)
  if (pendingRequest) return pendingRequest

  const request = readImageSize(url, () => new Image()).then((size) => {
    coverSizes.value = { ...coverSizes.value, [url]: size }
    coverSizeRequests.delete(url)
    return size
  })
  coverSizeRequests.set(url, request)
  return request
}

function loadCoverSizes(rows: BannerModel[]) {
  const urls = new Set(rows.map(row => row.cover).filter(url => Boolean(url)))
  for (const url of urls) {
    void ensureCoverSize(url)
  }
}

async function toggleBannerShow(row: BannerModel, nextShow: boolean) {
  if (togglingId.value) return
  const coverImageId = row.cover_image_id ? String(row.cover_image_id) : ''
  if (!coverImageId) {
    message.warning('这一条轮播缺少封面图片标识（历史数据），请在编辑弹窗中重新选择封面后保存')
    openEditEditor(row)
    return
  }

  togglingId.value = row.id
  try {
    const payload = buildBannerCreatePayload({
      coverImageId,
      title: row.title,
      href: row.href || '',
      show: nextShow,
    })
    await updateBanner(row.id, payload)
    row.show = nextShow
    message.success(nextShow ? '轮播已开启展示' : '轮播已隐藏')
  } catch (error) {
    message.error(error instanceof Error ? `状态切换失败：${error.message}` : '状态切换失败，请稍后重试')
  } finally {
    togglingId.value = ''
  }
}

function removeBanner(row: BannerModel) {
  dialog.warning({
    title: '删除轮播',
    content: row.href || row.title || String(row.id),
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await deleteBanners([row.id])
        message.success('已删除')
        await refreshBanners()
      } catch (error) {
        message.error(error instanceof Error ? `删除失败：${error.message}` : '删除失败，请稍后重试')
      }
    },
  })
}

watch(bannerPage, refreshBanners)
watch(bannerShowFilter, () => {
  if (bannerPage.value === 1) {
    void refreshBanners()
    return
  }
  bannerPage.value = 1
})
onMounted(() => {
  void refreshBanners()
})
</script>

<template>
  <NCard class="admin-card">
    <div class="banner-toolbar">
      <div class="banner-toolbar__left">
        <NSelect
          v-model:value="bannerShowFilter"
          :options="BANNER_SHOW_FILTER_OPTIONS"
          aria-label="展示状态筛选"
          class="banner-toolbar__filter" />
        <AdminInfoTip
          text="封面统一为 16:9 宽屏展示，卡片角标显示当前展示状态与图片像素尺寸；可直接行内切换显隐。"
          label="轮播运营说明" />
      </div>

      <NSpace :size="8" align="center">
        <NButton size="small" quaternary :loading="loadingBanners" @click="refreshBanners">刷新</NButton>
        <NButton type="primary" size="small" data-role="open-create-banner" @click="openCreateEditor">
          新增轮播
        </NButton>
      </NSpace>
    </div>

    <div v-if="loadingBanners && banners.length === 0" class="banner-loading">
      <NSpin size="small" />
    </div>

    <NEmpty v-else-if="!loadingBanners && banners.length === 0" description="暂无轮播配置" />

    <div v-else class="banner-grid">
      <article
        v-for="row in banners"
        :key="row.id"
        class="banner-card"
        :class="{ 'banner-card--hidden': !row.show }"
        data-role="banner-card"
        :data-id="row.id">
        <div class="banner-card__cover">
          <img v-if="row.cover" :src="row.cover" :alt="row.title || '轮播封面'">
          <div v-else class="banner-card__cover-empty" aria-hidden="true" />

          <span
            class="banner-card__badge banner-card__badge--status"
            :class="{ 'banner-card__badge--live': row.show }">
            {{ row.show ? '展示中' : '已隐藏' }}
          </span>
          <span class="banner-card__badge banner-card__badge--size tabular-nums">
            {{ coverSizeText(row) }}
          </span>
        </div>

        <div class="banner-card__body">
          <div class="banner-card__heading">
            <strong
              class="banner-card__title"
              :class="{ 'banner-card__title--empty': bannerTitleCell(row.title) === '未填写' }"
              :title="bannerTitleCell(row.title)">
              {{ bannerTitleCell(row.title) }}
            </strong>
            <span class="banner-card__time tabular-nums">{{ formatDateTime(row.updated_at) }}</span>
          </div>

          <p class="banner-card__href" :title="row.href || '未配置跳转地址'">
            <IconLink :size="13" aria-hidden="true" />
            <span>{{ row.href || '未配置跳转地址' }}</span>
          </p>

          <footer class="banner-card__foot">
            <div class="banner-card__toggle">
              <NSwitch
                size="small"
                :value="Boolean(row.show)"
                :loading="togglingId === row.id"
                :aria-label="row.show ? '当前展示中，点击隐藏' : '当前已隐藏，点击展示'"
                :data-role="`toggle-banner-${row.id}`"
                @update:value="(v: boolean) => void toggleBannerShow(row, v)" />
              <span class="banner-card__toggle-label">{{ row.show ? '前台展示' : '已隐藏' }}</span>
            </div>

            <div class="banner-card__actions">
              <NButton
                size="tiny"
                tertiary
                :data-role="`edit-banner-${row.id}`"
                @click="openEditEditor(row)">
                <template #icon><IconPencil :size="14" aria-hidden="true" /></template>
                编辑
              </NButton>
              <NButton
                size="tiny"
                tertiary
                type="error"
                :data-role="`delete-banner-${row.id}`"
                @click="removeBanner(row)">
                <template #icon><IconTrash :size="14" aria-hidden="true" /></template>
                删除
              </NButton>
            </div>
          </footer>
        </div>
      </article>
    </div>

    <div v-if="banners.length > 0 || bannerPage > 1" class="banner-pager">
      <NPagination
        :page="bannerPage"
        :page-count="hasMoreBanners ? bannerPage + 1 : bannerPage"
        @update:page="(next: number) => (bannerPage = next)" />
    </div>

    <BannerFormModal
      :show="editorVisible"
      :mode="editorMode"
      :banner="editorTarget"
      @update:show="value => (editorVisible = value)"
      @saved="refreshBanners" />
  </NCard>
</template>

<style scoped>
.banner-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.banner-toolbar__left {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.banner-toolbar__filter {
  width: 152px;
}

.banner-loading {
  display: flex;
  justify-content: center;
  padding: 2.5rem 0;
}

.banner-grid {
  display: grid;
  gap: 1rem;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

@media (max-width: 768px) {
  .banner-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

.banner-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  transition: border-color var(--motion-fast) var(--motion-ease);
}

@media (hover: hover) and (pointer: fine) {
  .banner-card:hover {
    border-color: var(--color-line-strong);
  }
}

.banner-card--hidden .banner-card__cover img {
  opacity: 0.65;
}

.banner-card__cover {
  position: relative;
  width: 100%;
  aspect-ratio: 16 / 9;
  overflow: hidden;
  background: var(--color-bg-subtle);
  border-bottom: 1px solid var(--color-line-faint);
}

.banner-card__cover img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
}

.banner-card__cover-empty {
  width: 100%;
  height: 100%;
}

.banner-card__badge {
  position: absolute;
  top: 0.5rem;
  padding: 0.125rem 0.5rem;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--color-surface-inverse) 78%, transparent);
  color: var(--color-on-inverse);
  font-size: 0.6875rem;
  line-height: 1.5;
}

.banner-card__badge--status {
  left: 0.5rem;
}

.banner-card__badge--live {
  background: var(--color-surface-inverse);
}

.banner-card__badge--size {
  right: 0.5rem;
  font-family: var(--font-mono);
}

.banner-card__body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.75rem 0.875rem;
}

.banner-card__heading {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.75rem;
}

.banner-card__title {
  min-width: 0;
  overflow: hidden;
  color: var(--color-ink);
  font-size: 0.9375rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.banner-card__title--empty {
  color: var(--color-ink-muted);
  font-weight: 400;
}

.banner-card__time {
  flex: 0 0 auto;
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.banner-card__href {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin: 0;
  min-width: 0;
  color: var(--color-ink-muted);
  font-family: var(--font-mono);
  font-size: 0.75rem;
}

.banner-card__href span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.banner-card__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-top: auto;
  padding-top: 0.5rem;
  border-top: 1px solid var(--color-line-faint);
}

.banner-card__toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
}

.banner-card__toggle-label {
  color: var(--color-ink-muted);
  font-size: 0.75rem;
}

.banner-card__actions {
  display: flex;
  align-items: center;
  gap: 0.375rem;
}

.banner-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 1rem;
}
</style>
