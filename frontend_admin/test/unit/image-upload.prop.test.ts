import fc from "fast-check";
import { describe, expect, it } from "vitest";
import { propParams } from "../helpers/proptest";
import type { ImageAuditStatus } from "~/types/api";
import {
  computeQetag,
  getQiniuUploadHost,
  uploadImageWithTransport,
  type ImageUploadPurpose,
  type ImageUploadTransport,
} from "~/utils/imageUploadCore";

const PENDING_STATUSES: readonly ImageAuditStatus[] = ["pending", "review"];
const REJECTED_STATUSES: readonly ImageAuditStatus[] = ["block", "deleted", "orphaned", "unknown"];
const ALL_AUDIT_STATUSES: readonly ImageAuditStatus[] = ["pass", ...PENDING_STATUSES, ...REJECTED_STATUSES];

const idArb = fc.stringMatching(/^[1-9][0-9]{0,18}$/);
const fileNameArb = fc.stringMatching(/^[a-z0-9_-]{1,16}\.(?:png|jpg|webp)$/);
const payloadArb = fc.uint8Array({ minLength: 1, maxLength: 48 });
const purposeArb = fc.constantFrom<ImageUploadPurpose | null | undefined>("cover", "avatar", null, undefined);
const regionArb = fc.oneof(
  fc.constantFrom("z0", "z1", "z2", "na0", "as0", "ap", undefined),
  fc.stringMatching(/^[a-z0-9-]{1,12}$/),
);

describe("BUG-221: admin imageUploadCore audit-status and QETag properties", () => {
  it("never throws missing-URL error for non-pass audit statuses on both skip_upload and direct upload paths", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom(...ALL_AUDIT_STATUSES),
        fc.boolean(),
        idArb,
        idArb,
        fileNameArb,
        purposeArb,
        async (auditStatus, skipUpload, imageId, uploadId, fileName, purpose) => {
          const seenPayloads: Array<Record<string, unknown>> = [];
          const transport: ImageUploadTransport = {
            createTask: async (req) => {
              seenPayloads.push(req as unknown as Record<string, unknown>);
              if (skipUpload) {
                return {
                  skip_upload: true,
                  status: "ready",
                  audit_status: auditStatus,
                  image_id: imageId,
                  url: "",
                  hash: req.hash,
                };
              }
              return {
                skip_upload: false,
                upload_id: uploadId,
                upload_token: "tok-1",
                object_key: `uploads/${fileName}`,
                region: "z0",
                status: "pending",
                audit_status: "pending",
                hash: req.hash,
              };
            },
            uploadToStorage: async () => undefined,
            getTaskStatus: async () => ({
              upload_id: uploadId,
              status: "ready",
              audit_status: auditStatus,
              image_id: imageId,
              url: "",
              hash: "h",
            }),
          };

          const file = new File([new Uint8Array([1, 2, 3])], fileName, { type: "image/png" });

          if (auditStatus === "pass") {
            await expect(
              uploadImageWithTransport(transport, file, { purpose, pollIntervalMs: 1, pollTimeoutMs: 200 }),
            ).rejects.toThrow("未返回图片 URL");
          } else {
            const result = await uploadImageWithTransport(transport, file, {
              purpose,
              pollIntervalMs: 1,
              pollTimeoutMs: 200,
            });
            expect(result.skipUpload).toBe(skipUpload);
            expect(result.auditStatus).toBe(auditStatus);
            expect(result.imageId).toBe(imageId);
            expect(result.message.length).toBeGreaterThan(0);
            if (PENDING_STATUSES.includes(auditStatus)) {
              expect(result.outcome).toBe("pending_audit");
            } else {
              expect(result.outcome).toBe("rejected");
            }
          }

          // Purpose contract: undefined -> "cover", null -> omitted, explicit -> forwarded.
          const sent = seenPayloads[0]!;
          if (purpose === null) {
            expect("purpose" in sent).toBe(false);
          } else {
            expect(sent.purpose).toBe(purpose ?? "cover");
          }
        },
      ),
      propParams(),
    );
  });

  it("returns ready outcome whenever non-empty url and imageId are present, and produces URL-safe deterministic QETag", async () => {
    const urlArb = fc.stringMatching(/^https:\/\/cdn\.example\.com\/[a-z0-9/_-]{3,32}\.webp$/);

    await fc.assert(
      fc.asyncProperty(payloadArb, urlArb, idArb, fc.boolean(), regionArb, async (bytes, url, imageId, skipUpload, region) => {
        const f1 = new File([bytes], "a.webp", { type: "image/webp" });
        const f2 = new File([bytes], "b.webp", { type: "image/webp" });
        const q1 = await computeQetag(f1);
        const q2 = await computeQetag(f2);
        expect(q1).toBe(q2);
        expect(q1).toMatch(/^[A-Za-z0-9_-]{28}$/);

        const host = getQiniuUploadHost(region);
        expect(host).toMatch(/^https:\/\/upload[a-z0-9-]*\.qiniup\.com$/);
        expect(getQiniuUploadHost("constructor")).toBe("https://upload.qiniup.com");
        expect(getQiniuUploadHost("toString")).toBe("https://upload.qiniup.com");
        expect(getQiniuUploadHost("__proto__")).toBe("https://upload.qiniup.com");

        const transport: ImageUploadTransport = {
          createTask: async (req) =>
            skipUpload
              ? {
                  skip_upload: true,
                  status: "ready",
                  audit_status: "pass",
                  image_id: imageId,
                  url,
                  hash: req.hash,
                }
              : {
                  skip_upload: false,
                  upload_id: "u1",
                  upload_token: "t1",
                  object_key: "k1",
                  region,
                  status: "pending",
                  audit_status: "pending",
                  hash: req.hash,
                },
          uploadToStorage: async () => undefined,
          getTaskStatus: async () => ({
            upload_id: "u1",
            status: "ready",
            audit_status: "pass",
            image_id: imageId,
            url,
            hash: q1,
          }),
        };

        const res = await uploadImageWithTransport(transport, f1, { pollIntervalMs: 1, pollTimeoutMs: 200 });
        expect(res).toMatchObject({
          outcome: "ready",
          url,
          imageId,
          hash: q1,
          skipUpload,
          auditStatus: "pass",
        });
      }),
      propParams(),
    );
  });
});
