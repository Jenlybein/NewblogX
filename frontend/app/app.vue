<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, watch } from "vue";
import {
  darkTheme,
  NConfigProvider,
  NDialogProvider,
  NLoadingBarProvider,
  NMessageProvider,
  NNotificationProvider,
  type GlobalTheme,
  type GlobalThemeOverrides,
} from "naive-ui";
import sora400Woff2 from "@fontsource/sora/files/sora-latin-400-normal.woff2";
import sora600Woff2 from "@fontsource/sora/files/sora-latin-600-normal.woff2";
import sora700Woff2 from "@fontsource/sora/files/sora-latin-700-normal.woff2";
import interWoff2 from "@fontsource-variable/inter/files/inter-latin-wght-normal.woff2";
import tokensCss from "~/assets/css/tokens.css?raw";
import JellyLauncher from "~/components/jelly/JellyLauncher.vue";
import { provideJellyAssistant } from "~/composables/useJellyAssistant";
import { provideJellyReaderContext } from "~/composables/useJellyReaderContext";
import { JELLY_CHAT_STORAGE_PREFIX } from "~/utils/jellyChatSync";
import { themeBodyClass, themeHtmlClass, themeRootClass } from "~/utils/themeClass";
import { buildThemeInitScript } from "~/utils/themePreference";
import { beginThemeSwitch } from "~/utils/themeTransition";
import { buildThemeColorMeta, parseThemeColorPalette } from "~/utils/themeColor";
import { buildReaderThemeOverrides, parseReaderThemePalette, parseReaderThemeScale } from "~/utils/readerTheme";
import {
  BRAND,
  brandAbsoluteAssetUrl,
  brandFullName,
  brandTitle,
} from "~/utils/brand";

const CursorCharm = defineAsyncComponent(() => import("~/components/deco/CursorCharm.vue"));
const JellyAiPanel = defineAsyncComponent(() => import("~/components/jelly/JellyAiPanel.vue"));

const route = useRoute();
const uiStore = useUiStore();
const siteStore = useSiteStore();
const isWriteRoute = computed(() => route.path === "/studio/write" || route.path.startsWith("/studio/write/"));

// 全站根层单次引导 + 提供捏捏共享状态实例：覆盖默认 / 创作 / 写作全部布局，
// 跨布局跳页时面板不销毁、正在进行的 SSE 流不断线（修订 ADR-0010 / 票 536）。
void siteStore.ensurePublicBootstrap();
const jellyAssistant = provideJellyAssistant();
const jellyReaderContext = provideJellyReaderContext();

// 按需挂载 AI 面板（与 DeferredAuthModal 同口径）：
// 首次打开或本机已有未过期对话记录时锁存挂载，既保住 5 分钟断点续传与跨标签页同步，
// 又把 2000+ 行面板与 Markdown/highlight.js/KaTeX 彻底拆出首屏阻塞入口包。
const jellyPanelMounted = ref(false);
watch(
  () => jellyAssistant.isOpen.value,
  (open) => {
    if (open) {
      jellyPanelMounted.value = true;
    }
  },
  { immediate: true },
);
onMounted(() => {
  if (jellyPanelMounted.value) {
    return;
  }
  try {
    for (let index = 0; index < window.localStorage.length; index += 1) {
      const key = window.localStorage.key(index);
      if (key && key.startsWith(JELLY_CHAT_STORAGE_PREFIX)) {
        jellyPanelMounted.value = true;
        break;
      }
    }
  } catch {
    // 隐私模式或禁用存储时忽略，点开浮球时照常按需加载。
  }
});

const theme = computed<GlobalTheme | null>(() => (uiStore.theme === "dark" ? darkTheme : null));

const runtimeConfig = useRuntimeConfig();
const ogImage = computed(() =>
  brandAbsoluteAssetUrl(String(runtimeConfig.public.siteUrl || ""), "og"),
);

// 状态栏颜色与页面底同源：亮暗两档都从 tokens.css 的 `--color-bg-page` 解析，
// 不在这里抄第二份色值（门禁也不允许裸 hex）。head 与首屏脚本共用这一份。
const themeColorPalette = parseThemeColorPalette(tokensCss);

useHead(() => ({
  titleTemplate: (chunk?: string) => brandTitle(chunk),
  meta: [
    { name: "description", content: BRAND.description },
    { property: "og:site_name", content: brandFullName() },
    { property: "og:type", content: "website" },
    { property: "og:title", content: brandFullName() },
    { property: "og:description", content: BRAND.description },
    { property: "og:image", content: ogImage.value },
    { property: "og:image:width", content: "1200" },
    { property: "og:image:height", content: "630" },
    { property: "og:image:alt", content: brandFullName() },
    { name: "twitter:card", content: "summary_large_image" },
    { name: "twitter:title", content: brandFullName() },
    { name: "twitter:description", content: BRAND.description },
    { name: "twitter:image", content: ogImage.value },
    // 随站点主题（不是只看系统偏好）切换移动端状态栏；tagPriority 把它排到
    // 下面的首屏脚本之前，脚本才能在水合前原地改写它。
    buildThemeColorMeta(uiStore.theme, themeColorPalette),
  ],
  link: [
    {
      rel: "preload",
      as: "font",
      type: "font/woff2",
      href: sora400Woff2,
      crossorigin: "anonymous",
    },
    {
      rel: "preload",
      as: "font",
      type: "font/woff2",
      href: sora600Woff2,
      crossorigin: "anonymous",
    },
    {
      rel: "preload",
      as: "font",
      type: "font/woff2",
      href: sora700Woff2,
      crossorigin: "anonymous",
    },
    {
      // 正文/UI 的 Inter 是可变的：一条 woff2 覆盖 100–900，首屏只需预加载这一条。
      rel: "preload",
      as: "font",
      type: "font/woff2",
      href: interWoff2,
      crossorigin: "anonymous",
    },
  ],
  // html 与 body 同一组类：首屏脚本在水合前先钉一次，水合后这里跟着 store 更新，
  // 保证用户切换后 html 上的旧类不会残留（否则 CSS 变量会一直停在暗/浅）。
  htmlAttrs: {
    class: themeHtmlClass(uiStore.theme),
  },
  bodyAttrs: {
    class: themeBodyClass(uiStore.theme),
  },
  // 首屏前置脚本：SSR 只认得 cookie、看不到系统偏好。没有 cookie 的新访客若系统是暗色，
  // 服务端会先渲染浅色、水合后才变暗（闪白）。这段脚本在水合前把根类钉成最终值，
  // 颜色由 CSS 变量瞬间生效，不改字号/间距。
  script: [{ key: "jelly-theme-init", innerHTML: buildThemeInitScript(themeColorPalette) }],
  // 无 JS（或脚本被拦）时兜底：首屏色带的 `.motion-reveal` 会把初态内联成 opacity:0，
  // 这条 noscript 样式用 !important 盖过内联样式，保证内容仍然可读 ——
  // 博客内容不能因为动效在 JS 之前就凭空消失。
  // （正文列表已不再以 opacity:0 起步，见票 443；所以这里只剩 `.motion-reveal` 一处。）
  noscript: [
    {
      innerHTML:
        "<style>.motion-reveal{opacity:1!important;transform:none!important}</style>",
    },
  ],
}));

// 主题覆盖：主色墨色（CTA 实心胶囊）+ info 功能蓝 + 圆角阶梯 + 中文 fallback 字体栈。
// 取值来自 tokens.css（颜色只有一个来源）；明暗各取同一组语义 token的第二份取值，
// 随当前主题切换（否则静态浅色值会在暗色下变成白块）。
const readerThemeScale = parseReaderThemeScale(tokensCss);
const themeOverrides = computed<GlobalThemeOverrides>(() =>
  buildReaderThemeOverrides(parseReaderThemePalette(tokensCss, uiStore.theme), readerThemeScale),
);

// 明暗切换同帧（票 428）：切换那一帧给根挂 `.theme-switching`，CSS 把全站颜色
// 过渡关掉 —— 纸面、结构线、玻璃在同一帧换完，不出现半明半暗的双色调瞬间。
// 两帧后守卫自己摘掉（规则与理由见 utils/themeTransition.ts）。
watch(
  () => uiStore.theme,
  () => beginThemeSwitch(),
);
</script>

<template>
  <NConfigProvider :theme="theme" :theme-overrides="themeOverrides">
    <!-- 库级「减少动态」：reducedMotion="user" 跟随系统设置，退化为一次性淡入（不再位移/缩放）。 -->
    <MotionConfig reduced-motion="user">
      <NNotificationProvider>
        <NMessageProvider>
          <NDialogProvider>
            <NLoadingBarProvider>
              <div :class="['min-h-screen', themeRootClass(uiStore.theme)]">
                <NuxtLoadingIndicator color="var(--color-ink)" />
                <NuxtRouteAnnouncer />
                <NuxtLayout>
                  <NuxtPage />
                </NuxtLayout>
                <!-- 光标挂件与全站常驻捏捏挂在应用根层（位于 NuxtLayout 之外）：
                     默认 / 创作 / 写作三个布局全部覆盖，跨布局跳页不断流。
                     ClientOnly：视口/AnimatePresence 退场仅在客户端有意义。 -->
                <ClientOnly>
                  <CursorCharm v-if="siteStore.deco?.charm?.enable" />
                  <JellyLauncher :assistant="jellyAssistant" :avoid-bottom-bar="isWriteRoute" />
                  <JellyAiPanel
                    v-if="jellyPanelMounted"
                    :assistant="jellyAssistant"
                    :reader-context="jellyReaderContext"
                    :ai-info="siteStore.aiInfo"
                    :avoid-bottom-bar="isWriteRoute"
                  />
                </ClientOnly>
              </div>
            </NLoadingBarProvider>
          </NDialogProvider>
        </NMessageProvider>
      </NNotificationProvider>
    </MotionConfig>
  </NConfigProvider>
</template>
