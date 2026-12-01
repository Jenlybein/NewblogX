<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { IconMenu2 } from '@tabler/icons-vue'
import AdminAvatar from '~/components/admin/AdminAvatar.vue'
import AdminBreadcrumb from '~/components/admin/AdminBreadcrumb.vue'
import AdminNavTree from '~/components/admin/AdminNavTree.vue'
import {
  ADMIN_NAV,
  ADMIN_NAV_TREE,
  activeGroupKeys,
  buildAdminBreadcrumb,
  buildAdminNavMenu,
  navItemByPath,
  reconcileExpandedGroups,
} from '~/utils/menu'
import { BRAND } from '~/utils/brand'
import {
  NDropdown,
  NLayout,
  NLayoutContent,
  NLayoutHeader,
  NLayoutSider,
  NSpace,
  useMessage,
} from 'naive-ui'

const route = useRoute()
const router = useRouter()
const config = useRuntimeConfig()
const auth = useAuthStore()
const message = useMessage()
const siderToggleRef = ref<HTMLInputElement | null>(null)

function closeSiderDrawer() {
  if (siderToggleRef.value?.checked) {
    siderToggleRef.value.checked = false
  }
}

function handleSiderKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    closeSiderDrawer()
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleSiderKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleSiderKeydown)
})

const fallbackNav = ADMIN_NAV[0]!
// 高亮 / 标题的唯一来源是拍平视图：按精确 path 查激活项，子项命中后标题取子项名。
const routeMeta = computed(() => navItemByPath(route.path) ?? fallbackNav)
// 面包屑：祖先链与当前项都来自菜单拍平视图，深链接进入时与菜单高亮同源。
// 顶栏已渲染当前页 <h1>，面包屑只保留上级祖先链，避免与主标题重复。
const breadcrumbItems = computed(() => buildAdminBreadcrumb(route.path))
const ancestorBreadcrumbs = computed(() => breadcrumbItems.value.slice(0, -1))
// 浏览器标签：具体页名由 app.vue 的 titleTemplate 统一补成「<页名> · JellyBin 管理后台」。
useHead({ title: computed(() => routeMeta.value.label) })

// 展开态：深链接到子项时含激活项的分组默认展开；同一路由下用户手动收起后保持收起。
const expandedKeys = ref<string[]>(activeGroupKeys(route.path))

function activateAdminToggle(event: KeyboardEvent) {
  if (event.key !== "Enter" && event.key !== " ") return
  event.preventDefault()
  const target = event.currentTarget as HTMLElement | null
  target?.click()
}
watch(
  () => route.path,
  (to, from) => {
    expandedKeys.value = reconcileExpandedGroups(to, from, expandedKeys.value)
    closeSiderDrawer()
  },
)

function toggleGroup(key: string) {
  expandedKeys.value = expandedKeys.value.includes(key)
    ? expandedKeys.value.filter(item => item !== key)
    : [...expandedKeys.value, key]
}

const menuEntries = computed(() =>
  buildAdminNavMenu(ADMIN_NAV_TREE, route.path, expandedKeys.value),
)

const userOptions = [
  { label: '刷新资料', key: 'refresh' },
  { label: '打开 Web 前台', key: 'web' },
  { label: '退出登录', key: 'logout' },
]

async function handleUserCommand(key: string) {
  if (key === 'refresh') {
    await auth.fetchCurrentUser()
    message.success('资料已刷新')
    return
  }

  if (key === 'web') {
    window.open(String(config.public.webSiteUrl || 'http://localhost:3000'), '_blank', 'noopener,noreferrer')
    return
  }

  if (key === 'logout') {
    await auth.logout()
    message.success('已退出后台')
    await router.push('/login')
  }
}
</script>

<template>
  <input id="admin-sider-toggle" ref="siderToggleRef" class="admin-sider-toggle" type="checkbox" aria-label="打开后台菜单">
  <label class="admin-sider-scrim" for="admin-sider-toggle" aria-label="关闭后台菜单" />

  <NLayout has-sider class="admin-shell">
    <NLayoutSider :width="240" bordered collapse-mode="width" :native-scrollbar="false" class="admin-sider">
      <label class="admin-sider-close" for="admin-sider-toggle" aria-label="收起后台菜单" role="button" tabindex="0" @keydown="activateAdminToggle">×</label>
      <div class="admin-brand">
        <AdminBrandLogo :size="36" />
        <div class="min-w-0">
          <AdminBrandWordmark size="sm" />
          <p class="m-0 truncate text-xs muted">{{ BRAND.tagline }}</p>
        </div>
      </div>

      <nav aria-label="后台导航">
        <AdminNavTree :entries="menuEntries" @toggle="toggleGroup" />
      </nav>
    </NLayoutSider>

    <!--
      右侧内容区是**自己的滚动容器**（票 481）：后台外壳固定一屏高，左栏与内容区
      各自滚动。以前两者共用文档滚动，于是「切页时 window.scrollTo(0,0)」会把左栏
      一起带回顶部 —— 菜单长的时候每点一次都要重新滚一遍。
    -->
    <NLayout class="admin-main-layout">
      <NLayoutHeader class="admin-header-bar">
        <header class="admin-header">
          <div class="admin-header__left">
            <label
              class="admin-header__menu-btn"
              for="admin-sider-toggle"
              role="button"
              tabindex="0"
              aria-label="打开后台菜单"
              @keydown="activateAdminToggle"
            >
              <IconMenu2 :size="20" :stroke-width="1.75" aria-hidden="true" />
            </label>

            <div class="admin-header__heading">
              <AdminBreadcrumb v-if="ancestorBreadcrumbs.length > 0" :items="ancestorBreadcrumbs" />
              <span v-if="ancestorBreadcrumbs.length > 0" class="admin-header__crumb-sep" aria-hidden="true">/</span>
              <h1 class="admin-page-title">{{ routeMeta.label }}</h1>
            </div>
          </div>

          <NSpace align="center" :size="10" class="shrink-0">
            <AdminThemeToggle />
            <NDropdown :options="userOptions" trigger="click" @select="handleUserCommand">
              <button class="admin-user-pill" type="button">
                <AdminAvatar :size="26" :src="auth.profileAvatar" :name="auth.profileName" fallback="管" />
                <span>{{ auth.profileName }}</span>
              </button>
            </NDropdown>
          </NSpace>
        </header>
      </NLayoutHeader>

      <NLayoutContent id="admin-content-scroll" class="admin-main">
        <main>
          <slot />
        </main>
      </NLayoutContent>
    </NLayout>
  </NLayout>
</template>


