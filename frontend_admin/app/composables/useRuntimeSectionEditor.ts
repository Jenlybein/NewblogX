import { inject, onMounted, ref, type InjectionKey, type Ref } from 'vue'
import { useMessage } from 'naive-ui'
import { createHttpRuntimeConfigTransport } from '~/services/runtimeConfigTransport'
import {
  formatRuntimeConfigError,
  loadRuntimeSlice,
  saveRuntimeSlice,
  type RuntimeConfigTransport,
  type RuntimeSliceId,
  type SliceSectionData,
} from '~/utils/runtimeConfigOwnership'

/**
 * 可选的注入键：组件单测可通过 `app.provide(RUNTIME_CONFIG_TRANSPORT_KEY, store)`
 * 注入有状态内存 store，不必 mock service 层。
 */
export const RUNTIME_CONFIG_TRANSPORT_KEY: InjectionKey<RuntimeConfigTransport> = Symbol(
  'runtime-config-transport',
)

export interface RuntimeSectionEditorOptions<T> {
  /** 显式传输端口（优先级高于 inject 与默认 HTTP 适配器）。 */
  transport?: RuntimeConfigTransport
  /** 加载与保存回填后的数据归一化（例如 decoParams / content_filter 默认数组补齐）。 */
  hydrate?: (raw: T) => T
  /** 保存前的本地校验或归一化（返回准备提交的快照）。 */
  prepare?: (draft: T) => T
  /** 每次加载或保存回填完成后的钩子（用于同步派生 ref / 脏标记基线）。 */
  onLoad?: (data: T) => void
  /** 加载失败提示文案。 */
  loadErrorMessage?: string
  /** 保存成功提示文案（支持动态函数，例如按当前 tab 给出不同文案）。 */
  saveSuccessMessage?: string | (() => string)
  /** 保存失败时的兜底前缀（后端有业务文案时优先显示后端文案）。 */
  saveErrorFallback?: string
  /** 是否在 onMounted 时自动加载（默认 true）。 */
  autoLoad?: boolean
  /** 静默模式：不弹 message toast，由调用方统一提示（例如同时保存两段的站点基础页）。 */
  silent?: boolean
}

export interface RuntimeSectionEditor<T> {
  /**
   * 当前表单状态。
   *
   * 沿用项目约定：初值为 `{} as T`，模板以 `v-if="loaded"` 门控，避免 `vue-tsc`
   * 在可空 ref + `v-model` 下丢失窄化。
   */
  data: Ref<T>
  loading: Ref<boolean>
  saving: Ref<boolean>
  loaded: Ref<boolean>
  error: Ref<string | null>
  load: () => Promise<boolean>
  save: () => Promise<boolean>
}

/**
 * 运行时配置切片的统一编辑会话。
 *
 * 封装加载、归一化、读-改-写（按 `RUNTIME_CONFIG_SLICES` 声明的归属范围）、
 * 保存后快照回填/重读，以及统一的错误提示。
 */
export function useRuntimeSectionEditor<Id extends RuntimeSliceId>(
  sliceId: Id,
  options: RuntimeSectionEditorOptions<SliceSectionData<Id>> = {},
): RuntimeSectionEditor<SliceSectionData<Id>> {
  type Data = SliceSectionData<Id>

  const injectedTransport = inject(RUNTIME_CONFIG_TRANSPORT_KEY, null)
  const transport = options.transport ?? injectedTransport ?? createHttpRuntimeConfigTransport()
  const message = options.silent ? null : useMessage()

  const data = ref({} as Data) as Ref<Data>
  const loading = ref(options.autoLoad !== false)
  const saving = ref(false)
  const loaded = ref(false)
  const error = ref<string | null>(null)

  function applyHydrated(raw: Data) {
    const next = options.hydrate ? options.hydrate(raw) : raw
    data.value = next
    options.onLoad?.(next)
  }

  async function load(): Promise<boolean> {
    loading.value = true
    error.value = null
    try {
      const raw = await loadRuntimeSlice(transport, sliceId)
      applyHydrated(raw)
      loaded.value = true
      return true
    } catch (err) {
      const msg = formatRuntimeConfigError(err, options.loadErrorMessage ?? '配置加载失败')
      error.value = msg
      message?.error(options.loadErrorMessage ?? msg)
      return false
    } finally {
      loading.value = false
    }
  }

  async function save(): Promise<boolean> {
    if (saving.value || loading.value) return false
    saving.value = true
    error.value = null
    try {
      const prepared = options.prepare ? options.prepare(data.value) : data.value
      const next = await saveRuntimeSlice(transport, sliceId, prepared)
      applyHydrated(next)
      if (options.saveSuccessMessage) {
        const text =
          typeof options.saveSuccessMessage === 'function'
            ? options.saveSuccessMessage()
            : options.saveSuccessMessage
        message?.success(text)
      }
      return true
    } catch (err) {
      const msg = formatRuntimeConfigError(err, options.saveErrorFallback ?? '保存失败')
      error.value = msg
      message?.error(msg)
      return false
    } finally {
      saving.value = false
    }
  }

  if (options.autoLoad !== false) {
    onMounted(() => {
      void load()
    })
  }

  return {
    data,
    loading,
    saving,
    loaded,
    error,
    load,
    save,
  }
}
