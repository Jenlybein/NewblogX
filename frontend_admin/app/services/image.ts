import type {
  CreateImageUploadTaskRequest,
  CreateImageUploadTaskResponseData,
  UploadTaskStatusResponseData,
} from "~/types/api";
import {
  computeQetag,
  UPLOAD_STAGE_LABELS,
  uploadImageWithTransport,
  type ImageUploadOutcome,
  type ImageUploadPurpose,
  type ImageUploadStage,
  type ImageUploadTransport,
  type PendingAuditImageUpload,
  type ReadyImageUpload,
  type RejectedImageUpload,
  type UploadImageByTaskOptions,
} from "~/utils/imageUploadCore";

export {
  computeQetag,
  UPLOAD_STAGE_LABELS,
  type ImageUploadOutcome,
  type ImageUploadPurpose,
  type ImageUploadStage,
  type PendingAuditImageUpload,
  type ReadyImageUpload,
  type RejectedImageUpload,
  type UploadImageByTaskOptions,
};

function api() {
  return useNuxtApp().$api;
}

export function createImageUploadTask(payload: CreateImageUploadTaskRequest) {
  return api().request<CreateImageUploadTaskResponseData, CreateImageUploadTaskRequest>("/images/upload-tasks", {
    method: "POST",
    body: payload,
  });
}

export function getImageUploadTaskStatus(uploadId: string) {
  return api().request<UploadTaskStatusResponseData>(`/images/upload-tasks/${uploadId}`);
}

const adminUploadTransport: ImageUploadTransport = {
  createTask: createImageUploadTask,
  getTaskStatus: getImageUploadTaskStatus,
};

export function uploadImageByTask(
  file: File,
  options: UploadImageByTaskOptions = {},
): Promise<ImageUploadOutcome> {
  return uploadImageWithTransport(adminUploadTransport, file, options);
}
