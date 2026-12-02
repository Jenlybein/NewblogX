/**
 * 服务端首屏渲染前等待公开站点引导配置落齐（全为 `{ auth: false }` 匿名公开接口）。
 *
 * 避免 `app.vue` 异步火发 `void siteStore.ensurePublicBootstrap()` 与 SSR 渲染 / Pinia 载荷序列化竞态，
 * 杜绝首页右栏骨架（`!siteStore.fetched`）、页脚备案号（`runtimeConfig.site_info.beian`）、
 * 页头写作开关及首屏尾迹模式在 SSR HTML 与客户端水合首帧不一致导致的 Hydration Mismatch。
 */
export default defineNuxtPlugin(async () => {
  const siteStore = useSiteStore();
  await siteStore.ensurePublicBootstrap();
});
