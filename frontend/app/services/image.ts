import { useNuxtApp } from "#imports";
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

export function createImageUploadTask(payload: CreateImageUploadTaskRequest) {
  return useNuxtApp().$api.request<CreateImageUploadTaskResponseData>("/api/images/upload-tasks", {
    method: "POST",
    body: payload,
  });
}

export function getImageUploadTaskStatus(uploadId: string) {
  return useNuxtApp().$api.request<UploadTaskStatusResponseData>(`/api/images/upload-tasks/${uploadId}`);
}

const readerUploadTransport: ImageUploadTransport = {
  createTask: createImageUploadTask,
  getTaskStatus: getImageUploadTaskStatus,
};

export function uploadImageByTask(
  file: File,
  options: UploadImageByTaskOptions = {},
): Promise<ImageUploadOutcome> {
  return uploadImageWithTransport(readerUploadTransport, file, options);
}
