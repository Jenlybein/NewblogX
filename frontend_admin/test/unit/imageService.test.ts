import { beforeEach, describe, expect, it, vi } from "vitest";
import { createImageUploadTask, getImageUploadTaskStatus, uploadImageByTask } from "~/services/image";

const requestMock = vi.fn();

describe("admin image service adapter", () => {
  beforeEach(() => {
    vi.stubGlobal("useNuxtApp", () => ({ $api: { request: requestMock } }));
    requestMock.mockReset();
  });

  it("posts upload tasks to /images/upload-tasks and gets status from /images/upload-tasks/:id", async () => {
    requestMock.mockResolvedValueOnce({
      skip_upload: true,
      url: "https://cdn.example.com/cover.png",
      image_id: "img-1",
      hash: "etag-1",
      status: "ready",
      audit_status: "pass",
    });

    const outcome = await uploadImageByTask(new File(["cover"], "cover.png", { type: "image/png" }), {
      purpose: "cover",
    });

    expect(requestMock).toHaveBeenCalledWith(
      "/images/upload-tasks",
      expect.objectContaining({
        method: "POST",
        body: expect.objectContaining({ file_name: "cover.png", purpose: "cover" }),
      }),
    );
    expect(outcome.outcome).toBe("ready");

    requestMock.mockResolvedValueOnce({ status: "ready" });
    await getImageUploadTaskStatus("task-7");
    expect(requestMock).toHaveBeenCalledWith("/images/upload-tasks/task-7");

    requestMock.mockResolvedValueOnce({ skip_upload: true });
    await createImageUploadTask({
      file_name: "b.png",
      size: 1,
      mime_type: "image/png",
      hash: "h",
    });
    expect(requestMock).toHaveBeenLastCalledWith(
      "/images/upload-tasks",
      expect.objectContaining({ method: "POST" }),
    );
  });
});
