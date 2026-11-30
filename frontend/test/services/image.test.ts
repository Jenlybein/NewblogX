import { beforeEach, describe, expect, it, vi } from "vitest";
import { createImageUploadTask, getImageUploadTaskStatus, uploadImageByTask } from "~/services/image";

const requestMock = vi.fn();

describe("reader image service adapter", () => {
  beforeEach(() => {
    vi.stubGlobal("__useNuxtAppMock", () => ({
      $api: { request: requestMock },
    }));
    requestMock.mockReset();
  });

  it("posts upload tasks to /api/images/upload-tasks and gets status from /api/images/upload-tasks/:id", async () => {
    requestMock.mockResolvedValueOnce({
      skip_upload: true,
      url: "https://cdn.example.com/a.png",
      image_id: "img-1",
      hash: "etag-1",
      status: "ready",
      audit_status: "pass",
    });

    const outcome = await uploadImageByTask(new File(["a"], "a.png", { type: "image/png" }), {
      purpose: "avatar",
    });

    expect(requestMock).toHaveBeenCalledWith(
      "/api/images/upload-tasks",
      expect.objectContaining({
        method: "POST",
        body: expect.objectContaining({ file_name: "a.png", purpose: "avatar" }),
      }),
    );
    expect(outcome.outcome).toBe("ready");

    requestMock.mockResolvedValueOnce({ status: "ready" });
    await getImageUploadTaskStatus("task-9");
    expect(requestMock).toHaveBeenCalledWith("/api/images/upload-tasks/task-9");

    requestMock.mockResolvedValueOnce({ skip_upload: true });
    await createImageUploadTask({
      file_name: "b.png",
      size: 1,
      mime_type: "image/png",
      hash: "h",
    });
    expect(requestMock).toHaveBeenLastCalledWith(
      "/api/images/upload-tasks",
      expect.objectContaining({ method: "POST" }),
    );
  });
});
