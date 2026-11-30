import type { SiteRuntimeConfig } from '~/types/api'
import type {
  ArticleReviewUpdatePayload,
  RuntimeConfigTransport,
  RuntimeSectionDataMap,
  RuntimeSectionName,
  RuntimeSectionWriteMap,
} from '~/utils/runtimeConfigOwnership'

/**
 * 运行时配置的 HTTP 传输适配器（唯一直接调用 `$api` 读写 `/site/*` 配置段的地方）。
 */
export function createHttpRuntimeConfigTransport(): RuntimeConfigTransport {
  function api() {
    return useNuxtApp().$api
  }

  return {
    readSection<S extends RuntimeSectionName>(section: S, options?: { timeoutMs?: number }) {
      return api().request<RuntimeSectionDataMap[S]>(`/site/admin/${section}`, {
        ...(options?.timeoutMs !== undefined ? { timeoutMs: options.timeoutMs } : {}),
      })
    },
    async writeSection<S extends RuntimeSectionName>(
      section: S,
      payload: RuntimeSectionWriteMap[S],
      options?: { timeoutMs?: number },
    ) {
      await api().request<unknown, RuntimeSectionWriteMap[S]>(`/site/${section}`, {
        method: 'PUT',
        body: payload,
        ...(options?.timeoutMs !== undefined ? { timeoutMs: options.timeoutMs } : {}),
      })
    },
    updateArticleReview(payload: ArticleReviewUpdatePayload) {
      return api().request<SiteRuntimeConfig, ArticleReviewUpdatePayload>('/site/article-review', {
        method: 'PUT',
        body: payload,
      })
    },
  }
}
