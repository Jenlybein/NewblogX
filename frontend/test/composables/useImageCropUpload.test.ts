import { beforeEach, describe, expect, it, vi } from "vitest";

import { useImageCropUpload } from "~/composables/useImageCropUpload";
import {
  COVER_SHAPE_OPTIONS,
  COVER_SHAPE_TARGET,
  type ShapedUploadFile,
} from "~/utils/imageShaping";
import type { ImageUploadOutcome } from "~/utils/imageUploadCore";

const measureImageMock = vi.hoisted(() => vi.fn());
const shapeForUploadMock = vi.hoisted(() => vi.fn());

vi.mock("~/utils/imageShaping", async (importOriginal) => {
  const actual = await importOriginal<typeof import("~/utils/imageShaping")>();
  return { ...actual, measureImage: measureImageMock, shapeForUpload: shapeForUploadMock };
});

function shapedCover(): ShapedUploadFile {
  return {
    file: new File(["shaped"], "cover.jpg", { type: "image/jpeg" }),
    previewUrl: "blob:shaped",
    size: { width: 1600, height: 900 },
  };
}

function readyOutcome(): ImageUploadOutcome {
  return {
    outcome: "ready",
    url: "https://cdn.example.com/cover.jpg",
    imageId: "img-1",
    hash: "etag-1",
    skipUpload: false,
    status: "ready",
    auditStatus: "pass",
  };
}

function harness(overrides: Record<string, unknown> = {}) {
  const upload = vi.fn(async () => readyOutcome());
  const requestFraming = vi.fn();
  const onReady = vi.fn();
  const onPendingAudit = vi.fn();
  const onRejected = vi.fn();
  const createPreviewUrl = vi.fn(() => "blob:crop-preview");
  const revokePreviewUrl = vi.fn();

  const flow = useImageCropUpload({
    options: COVER_SHAPE_OPTIONS,
    upload,
    requestFraming,
    onReady,
    onPendingAudit,
    onRejected,
    createPreviewUrl,
    revokePreviewUrl,
    ...overrides,
  });
  return { flow, upload, requestFraming, onReady, onPendingAudit, onRejected, createPreviewUrl, revokePreviewUrl };
}

const image = () => new File(["raw"], "selected.png", { type: "image/png" });

beforeEach(() => {
  measureImageMock.mockReset();
  shapeForUploadMock.mockReset();
  measureImageMock.mockResolvedValue({ width: 1920, height: 1080 });
  shapeForUploadMock.mockResolvedValue(shapedCover());
});

describe("useImageCropUpload · 合规图不弹窗（相差 ≤1%）", () => {
  it("先定形再上传并分发 ready 结果，uploading 自动复位", async () => {
    const { flow, upload, requestFraming, onReady } = harness();
    const original = image();

    const outcome = await flow.select(original);

    expect(measureImageMock).toHaveBeenCalledWith(original);
    expect(shapeForUploadMock).toHaveBeenCalledWith(original, COVER_SHAPE_OPTIONS);
    expect(requestFraming).not.toHaveBeenCalled();
    expect(upload).toHaveBeenCalledTimes(1);
    expect(onReady).toHaveBeenCalledWith(readyOutcome(), expect.objectContaining({ size: { width: 1600, height: 900 } }));
    expect(outcome?.outcome).toBe("ready");
    expect(flow.uploading.value).toBe(false);
  });
});

describe("useImageCropUpload · 不合规图先弹窗、管理预览 URL 生命周期", () => {
  it("不合规时保存 cropRequest 与 previewUrl，取消时释放 previewUrl 且不上传", async () => {
    measureImageMock.mockResolvedValue({ width: 1000, height: 1000 });
    const { flow, upload, requestFraming, createPreviewUrl, revokePreviewUrl } = harness();
    const original = image();

    const outcome = await flow.select(original);

    expect(outcome).toBeNull();
    expect(requestFraming).toHaveBeenCalledWith({ file: original, width: 1000, height: 1000 });
    expect(flow.cropRequest.value).toEqual({ file: original, width: 1000, height: 1000 });
    expect(flow.cropPreviewUrl.value).toBe("blob:crop-preview");
    expect(createPreviewUrl).toHaveBeenCalledWith(original);
    expect(shapeForUploadMock).not.toHaveBeenCalled();
    expect(upload).not.toHaveBeenCalled();

    flow.cancel("已取消");
    expect(flow.cropRequest.value).toBeNull();
    expect(flow.cropPreviewUrl.value).toBe("");
    expect(flow.stage.value).toBe("已取消");
    expect(revokePreviewUrl).toHaveBeenCalledWith("blob:crop-preview");
  });

  it("确认裁剪按选区定形再上传，并释放预览 URL", async () => {
    measureImageMock.mockResolvedValue({ width: 1000, height: 1000 });
    const { flow, upload, revokePreviewUrl } = harness();
    const original = image();
    const framing = { zoom: 2, centerX: 0.5, centerY: 0.5 };

    await flow.select(original);
    await flow.confirm(framing);

    expect(revokePreviewUrl).toHaveBeenCalledWith("blob:crop-preview");
    expect(shapeForUploadMock).toHaveBeenCalledWith(original, {
      ...COVER_SHAPE_OPTIONS,
      framing,
    });
    expect(shapeForUploadMock.mock.calls[0]?.[1]?.target).toEqual(COVER_SHAPE_TARGET);
    expect(upload).toHaveBeenCalledTimes(1);
    expect(flow.cropRequest.value).toBeNull();
  });
});

describe("useImageCropUpload · 审核结果分发与双向超时兜底", () => {
  it("pending_audit 分发给 onPendingAudit 并保留提示文案；rejected 分发给 onRejected", async () => {
    const pending: ImageUploadOutcome = {
      outcome: "pending_audit",
      auditStatus: "pending",
      message: "正在机器审核",
      skipUpload: false,
    };
    const h1 = harness({ upload: async () => pending });
    await h1.flow.select(image());
    expect(h1.onPendingAudit).toHaveBeenCalledWith(pending, expect.any(Object));
    expect(h1.onReady).not.toHaveBeenCalled();
    expect(h1.flow.stage.value).toBe("正在机器审核");

    const rejected: ImageUploadOutcome = {
      outcome: "rejected",
      auditStatus: "block",
      message: "图片包含违规内容",
      skipUpload: false,
    };
    const h2 = harness({ upload: async () => rejected });
    await h2.flow.select(image());
    expect(h2.onRejected).toHaveBeenCalledWith(rejected, expect.any(Object));
    expect(h2.flow.stage.value).toBe("");
  });

  it("select 与 confirm 两条路径都受超时兜底保护", async () => {
    const onError = vi.fn();
    measureImageMock.mockImplementation(() => new Promise(() => {}));
    const h1 = harness({ timeoutMs: 20, timeoutMessage: "处理超时", onError });
    await h1.flow.select(image());
    expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: "处理超时" }));
    expect(h1.flow.uploading.value).toBe(false);

    measureImageMock.mockResolvedValue({ width: 1000, height: 1000 });
    shapeForUploadMock.mockImplementation(() => new Promise(() => {}));
    const onConfirmError = vi.fn();
    const h2 = harness({ timeoutMs: 20, timeoutMessage: "确认超时", onError: onConfirmError });
    await h2.flow.select(image());
    await h2.flow.confirm({ zoom: 1, centerX: 0.5, centerY: 0.5 });
    expect(onConfirmError).toHaveBeenCalledWith(expect.objectContaining({ message: "确认超时" }));
    expect(h2.flow.uploading.value).toBe(false);
  });

  it("未提供 onError 时故障向上抛出", async () => {
    measureImageMock.mockRejectedValue(new Error("无法读取这张图片"));
    const { flow } = harness();
    await expect(flow.select(image())).rejects.toThrow("无法读取这张图片");
    expect(flow.uploading.value).toBe(false);
  });
});
