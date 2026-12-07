import type {
  CreateImageUploadTaskRequest,
  CreateImageUploadTaskResponseData,
  ImageAuditStatus,
  UploadTaskStatusResponseData,
} from "~/types/api";

const QINIU_UPLOAD_HOST_BY_REGION: Record<string, string> = {
  z0: "https://upload.qiniup.com",
  z1: "https://upload-z1.qiniup.com",
  z2: "https://upload-z2.qiniup.com",
  na0: "https://upload-na0.qiniup.com",
  as0: "https://upload-as0.qiniup.com",
  ap: "https://upload-ap-southeast-1.qiniup.com",
};
const DEFAULT_QINIU_UPLOAD_HOST = QINIU_UPLOAD_HOST_BY_REGION.z0 ?? "https://upload.qiniup.com";

export type ImageUploadStage =
  | "hashing"
  | "creating_task"
  | "uploading_to_qiniu"
  | "polling_status";

export const UPLOAD_STAGE_LABELS: Record<ImageUploadStage, string> = {
  hashing: "正在计算文件指纹…",
  creating_task: "正在创建上传任务…",
  uploading_to_qiniu: "正在上传到对象存储…",
  polling_status: "正在确认上传状态…",
};

/**
 * 上传用途：cover（16:9）/ avatar（1:1），省略默认 cover。
 *
 * `null` 表示**显式不声明用途**（私信发图是任意比例照片，#215 没有定形）：
 * 请求体不带 purpose，后端确认时不校验比例。别把 null 写成省略——省略会
 * 落到默认的 cover，私信图片会被 16:9 规则误判为失败。
 */
export type ImageUploadPurpose = "cover" | "avatar";

export interface StorageUploadParams {
  file: File;
  uploadToken: string;
  objectKey: string;
  region?: string;
  signal?: AbortSignal;
}

export interface ImageUploadTransport {
  createTask: (payload: CreateImageUploadTaskRequest) => Promise<CreateImageUploadTaskResponseData>;
  getTaskStatus: (uploadId: string) => Promise<UploadTaskStatusResponseData>;
  uploadToStorage?: (params: StorageUploadParams) => Promise<void>;
}

export interface UploadImageByTaskOptions {
  pollIntervalMs?: number;
  pollTimeoutMs?: number;
  onStage?: (stage: ImageUploadStage) => void;
  signal?: AbortSignal;
  purpose?: ImageUploadPurpose | null;
}

/** 审核通过且可用：保证 url 与 imageId 均非空。 */
export interface ReadyImageUpload {
  outcome: "ready";
  url: string;
  imageId: string;
  hash: string;
  skipUpload: boolean;
  uploadId?: string;
  status: string;
  auditStatus: ImageAuditStatus;
}

/** 已上传但尚未过审（机器审核或人工审核中）：不按错误处理，给出中性提示。 */
export interface PendingAuditImageUpload {
  outcome: "pending_audit";
  auditStatus: "pending" | "review";
  message: string;
  skipUpload: boolean;
  imageId?: string;
  uploadId?: string;
}

/** 图片不可用（违规 / 已删除 / 失效 / 状态异常）：给可操作的警告提示。 */
export interface RejectedImageUpload {
  outcome: "rejected";
  auditStatus: Exclude<ImageAuditStatus, "pass" | "pending" | "review">;
  message: string;
  skipUpload: boolean;
  imageId?: string;
  uploadId?: string;
}

/**
 * 图片上传的业务结果联合类型。
 *
 * 业务结论（就绪 / 审核中 / 被拒）以可判别联合返回，不再当作异常抛出；
 * 仅真正的故障（网络错误、七牛 HTTP 失败、任务失败、轮询超时、契约字段缺失）才 throw Error。
 */
export type ImageUploadOutcome =
  | ReadyImageUpload
  | PendingAuditImageUpload
  | RejectedImageUpload;

function sleep(ms: number) {
  return new Promise<void>((resolve) => setTimeout(resolve, ms));
}

function base64UrlFromBytes(bytes: Uint8Array) {
  let binary = "";
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

function rotateLeft(value: number, bits: number) {
  return ((value << bits) | (value >>> (32 - bits))) >>> 0;
}

function sha1BytesFallback(buffer: ArrayBuffer) {
  const input = new Uint8Array(buffer);
  const bitLength = input.length * 8;
  const totalLength = Math.ceil((input.length + 9) / 64) * 64;
  const message = new Uint8Array(totalLength);
  message.set(input);
  message[input.length] = 0x80;

  const view = new DataView(message.buffer);
  view.setUint32(totalLength - 8, Math.floor(bitLength / 0x100000000), false);
  view.setUint32(totalLength - 4, bitLength >>> 0, false);

  let h0 = 0x67452301;
  let h1 = 0xefcdab89;
  let h2 = 0x98badcfe;
  let h3 = 0x10325476;
  let h4 = 0xc3d2e1f0;
  const words = new Uint32Array(80);

  for (let offset = 0; offset < totalLength; offset += 64) {
    for (let index = 0; index < 16; index += 1) {
      words[index] = view.getUint32(offset + index * 4, false);
    }

    for (let index = 16; index < 80; index += 1) {
      words[index] = rotateLeft(
        words[index - 3]! ^ words[index - 8]! ^ words[index - 14]! ^ words[index - 16]!,
        1,
      );
    }

    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;

    for (let index = 0; index < 80; index += 1) {
      let f: number;
      let k: number;

      if (index < 20) {
        f = (b & c) | (~b & d);
        k = 0x5a827999;
      } else if (index < 40) {
        f = b ^ c ^ d;
        k = 0x6ed9eba1;
      } else if (index < 60) {
        f = (b & c) | (b & d) | (c & d);
        k = 0x8f1bbcdc;
      } else {
        f = b ^ c ^ d;
        k = 0xca62c1d6;
      }

      const temp = (rotateLeft(a, 5) + f + e + k + words[index]!) >>> 0;
      e = d;
      d = c;
      c = rotateLeft(b, 30);
      b = a;
      a = temp;
    }

    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
  }

  const digest = new Uint8Array(20);
  const digestView = new DataView(digest.buffer);
  const digestWords = [h0, h1, h2, h3, h4];
  digestWords.forEach((value, index) => digestView.setUint32(index * 4, value, false));
  return digest;
}

async function sha1Bytes(buffer: ArrayBuffer) {
  const subtle = globalThis.crypto?.subtle;
  if (subtle?.digest) {
    const digest = await subtle.digest("SHA-1", buffer);
    return new Uint8Array(digest);
  }
  return sha1BytesFallback(buffer);
}

export async function computeQetag(file: File): Promise<string> {
  const blockSize = 4 * 1024 * 1024;

  if (file.size <= blockSize) {
    const buffer = await file.arrayBuffer();
    const sha1 = await sha1Bytes(buffer);
    const result = new Uint8Array(1 + sha1.length);
    result[0] = 0x16;
    result.set(sha1, 1);
    return base64UrlFromBytes(result);
  }

  const parts: Uint8Array[] = [];
  for (let start = 0; start < file.size; start += blockSize) {
    const end = Math.min(start + blockSize, file.size);
    const chunk = await file.slice(start, end).arrayBuffer();
    const sha1 = await sha1Bytes(chunk);
    parts.push(sha1);
  }

  const merged = new Uint8Array(parts.length * 20);
  parts.forEach((part, index) => merged.set(part, index * 20));
  const allSha1 = await sha1Bytes(merged.buffer);
  const result = new Uint8Array(1 + allSha1.length);
  result[0] = 0x96;
  result.set(allSha1, 1);
  return base64UrlFromBytes(result);
}

export function getQiniuUploadHost(region?: string): string {
  if (!region || !Object.hasOwn(QINIU_UPLOAD_HOST_BY_REGION, region)) {
    return DEFAULT_QINIU_UPLOAD_HOST;
  }
  return QINIU_UPLOAD_HOST_BY_REGION[region] ?? DEFAULT_QINIU_UPLOAD_HOST;
}

export async function uploadToQiniu(params: StorageUploadParams): Promise<void> {
  const formData = new FormData();
  formData.append("token", params.uploadToken);
  formData.append("key", params.objectKey);
  formData.append("file", params.file, params.file.name);

  const response = await fetch(getQiniuUploadHost(params.region), {
    method: "POST",
    body: formData,
    signal: params.signal,
  });

  if (!response.ok) {
    throw new Error(`上传七牛失败（HTTP ${response.status}）`);
  }
}

type MissingUrlBuilder = (ctx: {
  skipUpload: boolean;
  imageId?: string;
  uploadId?: string;
}) => PendingAuditImageUpload | RejectedImageUpload | null;

/**
 * 表按契约枚举 `ImageAuditStatus` 列全：后端新增审核状态并重生成 openapi.d.ts 后，
 * 此处会直接编译报错，避免像 switch default 那样静默漏分支。
 */
const MISSING_URL_OUTCOMES: Record<ImageAuditStatus, MissingUrlBuilder> = {
  pending: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "pending_audit",
    auditStatus: "pending",
    message: skipUpload
      ? "这张图之前已上传，正在机器审核（通常几秒，通过后自动生效）"
      : "图片已上传，正在机器审核（通常几秒，通过后自动生效）",
    skipUpload,
    imageId,
    uploadId,
  }),
  review: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "pending_audit",
    auditStatus: "review",
    message: skipUpload
      ? "这张图之前已上传，正在人工审核（通过后才会生效）"
      : "图片已上传，正在人工审核（通过后才会生效）",
    skipUpload,
    imageId,
    uploadId,
  }),
  block: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "rejected",
    auditStatus: "block",
    message: "图片包含违规内容，已被拒绝并删除，请换一张",
    skipUpload,
    imageId,
    uploadId,
  }),
  deleted: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "rejected",
    auditStatus: "deleted",
    message: "这张图已被删除，请换一张",
    skipUpload,
    imageId,
    uploadId,
  }),
  orphaned: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "rejected",
    auditStatus: "orphaned",
    message: "这张图已失效，请换一张",
    skipUpload,
    imageId,
    uploadId,
  }),
  unknown: ({ skipUpload, imageId, uploadId }) => ({
    outcome: "rejected",
    auditStatus: "unknown",
    message: "这张图状态异常，请换一张后重试",
    skipUpload,
    imageId,
    uploadId,
  }),
  pass: () => null,
};

function settleUploadOutcome(input: {
  url?: string;
  imageId?: string;
  hash?: string;
  uploadId?: string;
  status?: string;
  auditStatus: ImageAuditStatus;
  skipUpload: boolean;
}): ImageUploadOutcome {
  if (!input.url) {
    const builder = MISSING_URL_OUTCOMES[input.auditStatus] as MissingUrlBuilder | undefined;
    const outcome = builder?.({
      skipUpload: input.skipUpload,
      imageId: input.imageId,
      uploadId: input.uploadId,
    });
    if (outcome) {
      return outcome;
    }
    throw new Error(
      input.skipUpload ? "上传任务命中秒传，但未返回图片 URL" : "上传任务已就绪，但未返回图片 URL",
    );
  }

  if (!input.imageId) {
    throw new Error("上传成功但缺少图片标识");
  }

  return {
    outcome: "ready",
    url: input.url,
    imageId: input.imageId,
    hash: input.hash ?? "",
    skipUpload: input.skipUpload,
    uploadId: input.uploadId,
    status: input.status ?? "ready",
    auditStatus: input.auditStatus,
  };
}

async function waitUploadReady(
  transport: ImageUploadTransport,
  uploadId: string,
  options: Pick<UploadImageByTaskOptions, "pollIntervalMs" | "pollTimeoutMs" | "signal">,
): Promise<UploadTaskStatusResponseData> {
  const pollIntervalMs = options.pollIntervalMs ?? 1500;
  const pollTimeoutMs = options.pollTimeoutMs ?? 30000;
  const startedAt = Date.now();

  while (Date.now() - startedAt < pollTimeoutMs) {
    if (options.signal?.aborted) {
      throw new Error("上传已取消");
    }

    const status = await transport.getTaskStatus(uploadId);
    if (status.status === "ready") {
      return status;
    }

    if (status.status === "failed") {
      throw new Error(status.error_msg || "图片上传任务失败");
    }

    await sleep(pollIntervalMs);
  }

  throw new Error("图片上传确认超时，请稍后重试");
}

export async function uploadImageWithTransport(
  transport: ImageUploadTransport,
  file: File,
  options: UploadImageByTaskOptions = {},
): Promise<ImageUploadOutcome> {
  options.onStage?.("hashing");
  const hash = await computeQetag(file);

  options.onStage?.("creating_task");
  const purpose = options.purpose === undefined ? "cover" : options.purpose;
  const task = await transport.createTask({
    file_name: file.name,
    size: file.size,
    mime_type: file.type || "application/octet-stream",
    hash,
    ...(purpose === null ? {} : { purpose }),
  });

  if (task.skip_upload) {
    return settleUploadOutcome({
      url: task.url,
      imageId: task.image_id,
      hash: task.hash || hash,
      status: task.status,
      auditStatus: task.audit_status,
      skipUpload: true,
    });
  }

  if (!task.upload_id || !task.upload_token || !task.object_key) {
    throw new Error("上传任务缺少必要字段（upload_id/upload_token/object_key）");
  }

  options.onStage?.("uploading_to_qiniu");
  const uploadStorage = transport.uploadToStorage ?? uploadToQiniu;
  await uploadStorage({
    file,
    uploadToken: task.upload_token,
    objectKey: task.object_key,
    region: task.region,
    signal: options.signal,
  });

  options.onStage?.("polling_status");
  const status = await waitUploadReady(transport, task.upload_id, options);
  return settleUploadOutcome({
    url: status.url,
    imageId: status.image_id,
    hash: status.hash || hash,
    uploadId: status.upload_id || task.upload_id,
    status: status.status,
    auditStatus: status.audit_status,
    skipUpload: false,
  });
}
