import { afterEach, describe, expect, it, vi } from "vitest";

import type {
  CreateImageUploadTaskRequest,
  CreateImageUploadTaskResponseData,
  ImageAuditStatus,
  UploadTaskStatusResponseData,
} from "~/types/api";
import {
  UPLOAD_STAGE_LABELS,
  computeQetag,
  getQiniuUploadHost,
  uploadImageWithTransport,
  uploadToQiniu,
  type ImageUploadStage,
  type ImageUploadTransport,
} from "~/utils/imageUploadCore";

function makeFile(content = "image-bytes", name = "cover.png", type = "image/png") {
  return new File([content], name, { type });
}

function makeSkipTask(
  overrides: Partial<CreateImageUploadTaskResponseData> = {},
): CreateImageUploadTaskResponseData {
  return {
    skip_upload: true,
    upload_id: "",
    provider: "qiniu",
    bucket: "blog",
    object_key: "",
    upload_token: "",
    region: "z0",
    expire_at: "",
    max_size: 5 * 1024 * 1024,
    image_id: "img-1",
    status: "ready",
    url: "https://cdn.example.com/a.png",
    hash: "etag-1",
    audit_status: "pass",
    ...overrides,
  };
}

function makePendingTask(
  overrides: Partial<CreateImageUploadTaskResponseData> = {},
): CreateImageUploadTaskResponseData {
  return {
    skip_upload: false,
    upload_id: "task-1",
    provider: "qiniu",
    bucket: "blog",
    object_key: "myblogx/images/20261130/etag-1",
    upload_token: "tok-1",
    region: "z2",
    expire_at: "2026-12-01T00:00:00Z",
    max_size: 5 * 1024 * 1024,
    image_id: "",
    status: "pending",
    url: "",
    hash: "etag-1",
    audit_status: "pending",
    ...overrides,
  };
}

function makeStatus(
  overrides: Partial<UploadTaskStatusResponseData> = {},
): UploadTaskStatusResponseData {
  return {
    upload_id: "task-1",
    image_id: "img-2",
    status: "ready",
    url: "https://cdn.example.com/b.png",
    audit_status: "pass",
    error_msg: "",
    hash: "etag-2",
    ...overrides,
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("imageUploadCore · QETag 与区域主机", () => {
  it("同内容计算稳定 URL-safe QETag", async () => {
    const file = makeFile("hello-qetag");
    const first = await computeQetag(file);
    const second = await computeQetag(file);

    expect(first).toBe(second);
    expect(first).toMatch(/^[A-Za-z0-9\-_]+$/);
  });

  it("WebCrypto 不可用时回退纯 JS SHA-1，结果与 WebCrypto 一致", async () => {
    const file = makeFile("fallback-sha1-check");
    const withCrypto = await computeQetag(file);

    vi.stubGlobal("crypto", {});
    const withFallback = await computeQetag(file);

    expect(withFallback).toBe(withCrypto);
  });

  it("超过 4MB 的多块文件走 0x96 多块哈希分支", async () => {
    const big = new File([new Uint8Array(4 * 1024 * 1024 + 16)], "big.png", { type: "image/png" });
    const etag = await computeQetag(big);
    expect(etag.startsWith("l")).toBe(true); // 0x96 base64url 首字符为 'l'
  });

  it("按 region 映射七牛直传域名，未知或空值回落 z0", () => {
    expect(getQiniuUploadHost("z0")).toBe("https://upload.qiniup.com");
    expect(getQiniuUploadHost("z2")).toBe("https://upload-z2.qiniup.com");
    expect(getQiniuUploadHost("ap")).toBe("https://upload-ap-southeast-1.qiniup.com");
    expect(getQiniuUploadHost("unknown-region")).toBe("https://upload.qiniup.com");
    expect(getQiniuUploadHost(undefined)).toBe("https://upload.qiniup.com");
  });

  it("uploadToQiniu 提交 FormData 并在 HTTP 非 2xx 时抛出故障", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce({ ok: true }).mockResolvedValueOnce({ ok: false, status: 502 });
    vi.stubGlobal("fetch", fetchMock);

    await uploadToQiniu({
      file: makeFile(),
      uploadToken: "tok",
      objectKey: "key",
      region: "z1",
    });
    expect(fetchMock).toHaveBeenCalledWith(
      "https://upload-z1.qiniup.com",
      expect.objectContaining({ method: "POST" }),
    );

    await expect(
      uploadToQiniu({ file: makeFile(), uploadToken: "tok", objectKey: "key" }),
    ).rejects.toThrow("上传七牛失败（HTTP 502）");
  });

  it("中央阶段文案表覆盖全部四个阶段", () => {
    expect(Object.keys(UPLOAD_STAGE_LABELS).sort()).toEqual([
      "creating_task",
      "hashing",
      "polling_status",
      "uploading_to_qiniu",
    ]);
  });
});

describe("imageUploadCore · 秒传命中 × 7 种审核状态", () => {
  it("pass + url + image_id → outcome=ready", async () => {
    const createdPayloads: CreateImageUploadTaskRequest[] = [];
    const uploadToStorage = vi.fn();
    const transport: ImageUploadTransport = {
      createTask: async (payload) => {
        createdPayloads.push(payload);
        return makeSkipTask();
      },
      getTaskStatus: vi.fn(),
      uploadToStorage,
    };

    const stages: ImageUploadStage[] = [];
    const result = await uploadImageWithTransport(transport, makeFile(), {
      purpose: "avatar",
      onStage: (s) => stages.push(s),
    });

    expect(stages).toEqual(["hashing", "creating_task"]);
    expect(uploadToStorage).not.toHaveBeenCalled();
    expect(createdPayloads[0]?.purpose).toBe("avatar");
    expect(result).toEqual({
      outcome: "ready",
      url: "https://cdn.example.com/a.png",
      imageId: "img-1",
      hash: "etag-1",
      skipUpload: true,
      uploadId: undefined,
      status: "ready",
      auditStatus: "pass",
    });
  });

  it("省略 purpose 默认 cover；purpose: null 时请求体不带 purpose", async () => {
    const payloads: CreateImageUploadTaskRequest[] = [];
    const transport: ImageUploadTransport = {
      createTask: async (p) => {
        payloads.push(p);
        return makeSkipTask();
      },
      getTaskStatus: vi.fn(),
    };

    await uploadImageWithTransport(transport, makeFile());
    await uploadImageWithTransport(transport, makeFile(), { purpose: null });

    expect(payloads[0]?.purpose).toBe("cover");
    expect(payloads[1]).not.toHaveProperty("purpose");
  });

  it.each<[Extract<ImageAuditStatus, "pending" | "review">, string]>([
    ["pending", "这张图之前已上传，正在机器审核（通常几秒，通过后自动生效）"],
    ["review", "这张图之前已上传，正在人工审核（通过后才会生效）"],
  ])("秒传命中 %s → outcome=pending_audit（不抛异常）", async (auditStatus, expectedMessage) => {
    const transport: ImageUploadTransport = {
      createTask: async () => makeSkipTask({ url: "", audit_status: auditStatus }),
      getTaskStatus: vi.fn(),
    };

    const result = await uploadImageWithTransport(transport, makeFile());
    expect(result).toEqual({
      outcome: "pending_audit",
      auditStatus,
      message: expectedMessage,
      skipUpload: true,
      imageId: "img-1",
      uploadId: undefined,
    });
  });

  it.each<[Exclude<ImageAuditStatus, "pass" | "pending" | "review">, string]>([
    ["block", "图片包含违规内容，已被拒绝并删除，请换一张"],
    ["deleted", "这张图已被删除，请换一张"],
    ["orphaned", "这张图已失效，请换一张"],
    ["unknown", "这张图状态异常，请换一张后重试"],
  ])("秒传命中 %s → outcome=rejected（不抛异常）", async (auditStatus, expectedMessage) => {
    const transport: ImageUploadTransport = {
      createTask: async () => makeSkipTask({ url: "", audit_status: auditStatus }),
      getTaskStatus: vi.fn(),
    };

    const result = await uploadImageWithTransport(transport, makeFile());
    expect(result).toEqual({
      outcome: "rejected",
      auditStatus,
      message: expectedMessage,
      skipUpload: true,
      imageId: "img-1",
      uploadId: undefined,
    });
  });

  it("秒传 pass 但缺 URL 或缺 image_id → 抛出故障", async () => {
    const noUrl: ImageUploadTransport = {
      createTask: async () => makeSkipTask({ url: "", audit_status: "pass" }),
      getTaskStatus: vi.fn(),
    };
    await expect(uploadImageWithTransport(noUrl, makeFile())).rejects.toThrow("上传任务命中秒传，但未返回图片 URL");

    const noId: ImageUploadTransport = {
      createTask: async () => makeSkipTask({ image_id: "", url: "https://cdn.example.com/a.png" }),
      getTaskStatus: vi.fn(),
    };
    await expect(uploadImageWithTransport(noId, makeFile())).rejects.toThrow("上传成功但缺少图片标识");
  });
});

describe("imageUploadCore · 直传 + 轮询 × 7 种审核状态与故障", () => {
  it("直传后轮询从 pending 到 ready(pass) → outcome=ready", async () => {
    const uploadToStorage = vi.fn().mockResolvedValue(undefined);
    const getTaskStatus = vi
      .fn()
      .mockResolvedValueOnce(makeStatus({ status: "pending", url: "", audit_status: "pending" }))
      .mockResolvedValueOnce(makeStatus({ status: "ready", url: "https://cdn.example.com/b.png", audit_status: "pass" }));
    const stages: ImageUploadStage[] = [];

    const result = await uploadImageWithTransport(
      { createTask: async () => makePendingTask(), getTaskStatus, uploadToStorage },
      makeFile(),
      { pollIntervalMs: 1, pollTimeoutMs: 500, onStage: (s) => stages.push(s) },
    );

    expect(stages).toEqual(["hashing", "creating_task", "uploading_to_qiniu", "polling_status"]);
    expect(uploadToStorage).toHaveBeenCalledTimes(1);
    expect(getTaskStatus).toHaveBeenCalledTimes(2);
    expect(result).toEqual({
      outcome: "ready",
      url: "https://cdn.example.com/b.png",
      imageId: "img-2",
      hash: "etag-2",
      skipUpload: false,
      uploadId: "task-1",
      status: "ready",
      auditStatus: "pass",
    });
  });

  it.each<[Extract<ImageAuditStatus, "pending" | "review">, string]>([
    ["pending", "图片已上传，正在机器审核（通常几秒，通过后自动生效）"],
    ["review", "图片已上传，正在人工审核（通过后才会生效）"],
  ])("轮询就绪但 audit_status=%s → outcome=pending_audit", async (auditStatus, expectedMessage) => {
    const result = await uploadImageWithTransport(
      {
        createTask: async () => makePendingTask(),
        getTaskStatus: async () => makeStatus({ status: "ready", url: "", audit_status: auditStatus }),
        uploadToStorage: async () => {},
      },
      makeFile(),
      { pollIntervalMs: 1 },
    );

    expect(result).toEqual({
      outcome: "pending_audit",
      auditStatus,
      message: expectedMessage,
      skipUpload: false,
      imageId: "img-2",
      uploadId: "task-1",
    });
  });

  it.each<[Exclude<ImageAuditStatus, "pass" | "pending" | "review">, string]>([
    ["block", "图片包含违规内容，已被拒绝并删除，请换一张"],
    ["deleted", "这张图已被删除，请换一张"],
    ["orphaned", "这张图已失效，请换一张"],
    ["unknown", "这张图状态异常，请换一张后重试"],
  ])("轮询就绪但 audit_status=%s → outcome=rejected", async (auditStatus, expectedMessage) => {
    const result = await uploadImageWithTransport(
      {
        createTask: async () => makePendingTask(),
        getTaskStatus: async () => makeStatus({ status: "ready", url: "", audit_status: auditStatus }),
        uploadToStorage: async () => {},
      },
      makeFile(),
      { pollIntervalMs: 1 },
    );

    expect(result).toEqual({
      outcome: "rejected",
      auditStatus,
      message: expectedMessage,
      skipUpload: false,
      imageId: "img-2",
      uploadId: "task-1",
    });
  });

  it("缺少 upload_id / upload_token / object_key 时抛出故障", async () => {
    await expect(
      uploadImageWithTransport(
        {
          createTask: async () => makePendingTask({ upload_token: "" }),
          getTaskStatus: vi.fn(),
          uploadToStorage: vi.fn(),
        },
        makeFile(),
      ),
    ).rejects.toThrow("上传任务缺少必要字段");
  });

  it("轮询返回 failed / 超时 / 取消 / pass 缺 URL 时抛出故障", async () => {
    await expect(
      uploadImageWithTransport(
        {
          createTask: async () => makePendingTask(),
          getTaskStatus: async () => makeStatus({ status: "failed", error_msg: "比例不符" }),
          uploadToStorage: async () => {},
        },
        makeFile(),
        { pollIntervalMs: 1 },
      ),
    ).rejects.toThrow("比例不符");

    await expect(
      uploadImageWithTransport(
        {
          createTask: async () => makePendingTask(),
          getTaskStatus: async () => makeStatus({ status: "pending", url: "" }),
          uploadToStorage: async () => {},
        },
        makeFile(),
        { pollIntervalMs: 5, pollTimeoutMs: 15 },
      ),
    ).rejects.toThrow("图片上传确认超时");

    const controller = new AbortController();
    controller.abort();
    await expect(
      uploadImageWithTransport(
        {
          createTask: async () => makePendingTask(),
          getTaskStatus: vi.fn(),
          uploadToStorage: async () => {},
        },
        makeFile(),
        { signal: controller.signal },
      ),
    ).rejects.toThrow("上传已取消");

    await expect(
      uploadImageWithTransport(
        {
          createTask: async () => makePendingTask(),
          getTaskStatus: async () => makeStatus({ status: "ready", url: "", audit_status: "pass" }),
          uploadToStorage: async () => {},
        },
        makeFile(),
        { pollIntervalMs: 1 },
      ),
    ).rejects.toThrow("上传任务已就绪，但未返回图片 URL");
  });
});
