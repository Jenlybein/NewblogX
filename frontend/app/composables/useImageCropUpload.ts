import { ref, type Ref } from "vue";

import {
  measureImage,
  needsFraming,
  shapeForUpload,
  type ShapeFramingState,
  type ShapeImageOptions,
  type ShapeImageTarget,
  type ShapedUploadFile,
} from "~/utils/imageShaping";
import {
  UPLOAD_STAGE_LABELS,
  type ImageUploadOutcome,
  type ImageUploadStage,
  type PendingAuditImageUpload,
  type ReadyImageUpload,
  type RejectedImageUpload,
} from "~/utils/imageUploadCore";

/**
 * 裁剪窗与上传的深编排（#215 / P4 深化）：五个封面/头像入口共用这一份实现。
 *
 * 统一接管：
 *   1. 裁剪请求与本地预览 object URL 生命周期（创建 / 释放 / 取消重置）；
 *   2. 上传中状态与阶段文案（基于中央 `UPLOAD_STAGE_LABELS`，不再各处复制 `mapUploadStage`）；
 *   3. select 与 confirm 两条路径统一的 60s 防死锁超时（`withTimeout`）；
 *   4. 比例判定 → 定形 → 上传 → 强类型 `ImageUploadOutcome`（ready / pending_audit / rejected）分发。
 */
export interface ImageFramingRequest {
  /** 用户选的原图（确认前不上传、不产生任何文件）。 */
  file: File;
  /** 原图像素尺寸：裁剪窗据此决定可拖动的余量。 */
  width: number;
  height: number;
}

/** 量原图尺寸（默认浏览器解码；测试注入假实现）。 */
export type CropMeasure = (file: File) => Promise<ShapeImageTarget>;

/** 定形（默认 `shapeForUpload`；测试注入假实现）。 */
export type CropShaper = (file: File, options: ShapeImageOptions) => Promise<ShapedUploadFile>;

export interface ImageCropUploadMessages {
  checking?: string;
  framingRequired?: string;
  shapingConfirm?: string;
  uploading?: string;
  cancelled?: string;
}

export interface ImageCropUploadDeps {
  /** 该入口的目标比例/尺寸/输出格式（封面 16:9 或头像 1:1）。 */
  options: ShapeImageOptions;
  /** 定形产物就绪后执行上传，返回强类型业务结果联合（原图永不进入这一步）。 */
  upload: (
    shaped: ShapedUploadFile,
    onStage: (stage: ImageUploadStage) => void,
  ) => Promise<ImageUploadOutcome>;
  /** 比例不合规时的通知回调（composable 已同步写入 cropRequest 与 cropPreviewUrl）。 */
  requestFraming?: (request: ImageFramingRequest) => void;
  /** 定形完成、开始上传前触发，供宿主展示本地定形预览（ADR-0013 决策 5）。 */
  onShaped?: (shaped: ShapedUploadFile) => void;
  /** 审核通过且 url/imageId 齐备。 */
  onReady?: (result: ReadyImageUpload, shaped: ShapedUploadFile) => void | Promise<void>;
  /** 上传成功但图片正在机器/人工审核中（不按错误处理）。 */
  onPendingAudit?: (result: PendingAuditImageUpload, shaped: ShapedUploadFile) => void;
  /** 图片被拒/已删/失效（可操作警告，不按故障处理）。 */
  onRejected?: (result: RejectedImageUpload, shaped: ShapedUploadFile) => void;
  /** 真正的故障（解码失败、定形失败、网络错误、超时等）；未提供时向上抛出。 */
  onError?: (error: unknown) => void;
  /** 兜底超时毫秒数，默认 60_000；<= 0 表示关闭超时。 */
  timeoutMs?: number;
  /** 超时错误文案。 */
  timeoutMessage?: string;
  /** 阶段文案覆写（默认取 UPLOAD_STAGE_LABELS）。 */
  stageLabels?: Partial<Record<ImageUploadStage, string>>;
  /** 各步骤提示文案。 */
  messages?: ImageCropUploadMessages;
  measure?: CropMeasure;
  shape?: CropShaper;
  createPreviewUrl?: (blob: Blob) => string;
  revokePreviewUrl?: (url: string) => void;
}

export interface ImageCropUploadController {
  cropRequest: Ref<ImageFramingRequest | null>;
  cropPreviewUrl: Ref<string>;
  uploading: Ref<boolean>;
  stage: Ref<string>;
  select: (file: File) => Promise<ImageUploadOutcome | null>;
  confirm: (framing: ShapeFramingState) => Promise<ImageUploadOutcome | null>;
  cancel: (cancelledMessage?: string) => void;
  reset: () => void;
  mapStage: (stageKey: ImageUploadStage) => void;
}

const DEFAULT_TIMEOUT_MS = 60_000;
const DEFAULT_TIMEOUT_MESSAGE = "图片处理超时，请换一张图重试";

function defaultCreatePreviewUrl(blob: Blob): string {
  try {
    return typeof URL.createObjectURL === "function" ? URL.createObjectURL(blob) : "";
  } catch {
    return "";
  }
}

function defaultRevokePreviewUrl(url: string): void {
  if (!url) return;
  try {
    if (typeof URL.revokeObjectURL === "function") URL.revokeObjectURL(url);
  } catch {
    // 已释放或环境不支持：忽略。
  }
}

async function withTimeout<T>(task: Promise<T>, ms: number, message: string): Promise<T> {
  if (ms <= 0) {
    return task;
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      task,
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(new Error(message)), ms);
      }),
    ]);
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}

export function useImageCropUpload(deps: ImageCropUploadDeps): ImageCropUploadController {
  const measure = deps.measure ?? ((file: File) => measureImage(file));
  const shape = deps.shape ?? ((file: File, options: ShapeImageOptions) => shapeForUpload(file, options));
  const createPreview = deps.createPreviewUrl ?? defaultCreatePreviewUrl;
  const revokePreview = deps.revokePreviewUrl ?? defaultRevokePreviewUrl;
  const timeoutMs = deps.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const timeoutMessage = deps.timeoutMessage ?? DEFAULT_TIMEOUT_MESSAGE;

  const cropRequest = ref<ImageFramingRequest | null>(null);
  const cropPreviewUrl = ref("");
  const uploading = ref(false);
  const stage = ref("");

  function clearCropState(): void {
    const url = cropPreviewUrl.value;
    cropPreviewUrl.value = "";
    cropRequest.value = null;
    revokePreview(url);
  }

  function mapStage(stageKey: ImageUploadStage): void {
    stage.value = deps.stageLabels?.[stageKey] ?? UPLOAD_STAGE_LABELS[stageKey];
  }

  async function dispatchOutcome(outcome: ImageUploadOutcome, shaped: ShapedUploadFile): Promise<ImageUploadOutcome> {
    switch (outcome.outcome) {
      case "ready":
        await deps.onReady?.(outcome, shaped);
        return outcome;
      case "pending_audit":
        stage.value = outcome.message;
        deps.onPendingAudit?.(outcome, shaped);
        return outcome;
      case "rejected":
        stage.value = "";
        deps.onRejected?.(outcome, shaped);
        return outcome;
    }
  }

  async function shapeAndUpload(file: File, framing?: ShapeFramingState): Promise<ImageUploadOutcome> {
    const options = framing ? { ...deps.options, framing } : deps.options;
    const shaped = await shape(file, options);
    deps.onShaped?.(shaped);
    if (deps.messages?.uploading) {
      stage.value = deps.messages.uploading;
    }
    const outcome = await deps.upload(shaped, mapStage);
    return dispatchOutcome(outcome, shaped);
  }

  async function runGuarded<T>(task: () => Promise<T>): Promise<T | null> {
    uploading.value = true;
    try {
      return await withTimeout(task(), timeoutMs, timeoutMessage);
    } catch (error) {
      stage.value = "";
      if (deps.onError) {
        deps.onError(error);
        return null;
      }
      throw error;
    } finally {
      uploading.value = false;
    }
  }

  /** 选完图后的唯一入口。 */
  async function select(file: File): Promise<ImageUploadOutcome | null> {
    clearCropState();
    stage.value = deps.messages?.checking ?? "正在检查图片比例…";
    return runGuarded(async () => {
      const size = await measure(file);
      if (needsFraming(size, deps.options.target)) {
        const request: ImageFramingRequest = { file, width: size.width, height: size.height };
        cropRequest.value = request;
        cropPreviewUrl.value = createPreview(file);
        if (deps.messages?.framingRequired) {
          stage.value = deps.messages.framingRequired;
        }
        if (deps.requestFraming) {
          deps.requestFraming(request);
        }
        return null;
      }
      return shapeAndUpload(file);
    });
  }

  /** 裁剪窗确认：把选区烤进新文件再上传。 */
  async function confirm(framing: ShapeFramingState): Promise<ImageUploadOutcome | null> {
    const request = cropRequest.value;
    if (!request) {
      return null;
    }
    clearCropState();
    stage.value = deps.messages?.shapingConfirm ?? "正在按选定区域定形图片…";
    return runGuarded(() => shapeAndUpload(request.file, framing));
  }

  /** 裁剪窗取消：中止本次上传、释放本地预览。 */
  function cancel(cancelledMessage?: string): void {
    clearCropState();
    stage.value = cancelledMessage ?? deps.messages?.cancelled ?? "已取消本次上传";
  }

  /** 清空裁剪状态与阶段提示。 */
  function reset(): void {
    clearCropState();
    stage.value = "";
  }

  return {
    cropRequest,
    cropPreviewUrl,
    uploading,
    stage,
    select,
    confirm,
    cancel,
    reset,
    mapStage,
  };
}
