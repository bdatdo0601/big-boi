import { describe, expect, it } from "vitest";

import {
  MAX_GALLERY_UPLOAD_BYTES,
  removeQueuedUploadById,
  validateGalleryUploadFile,
} from "../src/lib/galleryUpload.js";

describe("galleryUpload helpers", () => {
  it("validates image MIME types, HEIC fallbacks, non-empty content, and 25 MiB limit", () => {
    expect(
      validateGalleryUploadFile({ name: "photo.jpg", size: 1024, type: "image/jpeg" }),
    ).toEqual({ valid: true });

    expect(
      validateGalleryUploadFile({
        name: "diagram.svg",
        size: MAX_GALLERY_UPLOAD_BYTES,
        type: "image/svg+xml",
      }),
    ).toEqual({ valid: true });

    expect(
      validateGalleryUploadFile({
        name: "IMG_1234.HEIC",
        size: 2048,
        type: "application/octet-stream",
      }),
    ).toEqual({ valid: true });

    expect(validateGalleryUploadFile({ name: "empty.png", size: 0, type: "image/png" })).toEqual({
      valid: false,
      reason: "file is empty",
    });

    expect(
      validateGalleryUploadFile({
        name: "huge.png",
        size: MAX_GALLERY_UPLOAD_BYTES + 1,
        type: "image/png",
      }),
    ).toEqual({
      valid: false,
      reason: "exceeds 25 MiB limit",
    });

    expect(
      validateGalleryUploadFile({ name: "doc.pdf", size: 4096, type: "application/pdf" }),
    ).toEqual({
      valid: false,
      reason: "unsupported file type",
    });

    expect(validateGalleryUploadFile({ name: "notes.txt", size: 512, type: "" })).toEqual({
      valid: false,
      reason: "unsupported file type",
    });
  });

  it("removes completed uploads from queue without mutating the original list", () => {
    const queue = [
      { id: "a", name: "first.jpg" },
      { id: "b", name: "second.jpg" },
      { id: "c", name: "third.jpg" },
    ] as const;

    const afterFirst = removeQueuedUploadById(queue, "a");

    expect(afterFirst).toEqual([
      { id: "b", name: "second.jpg" },
      { id: "c", name: "third.jpg" },
    ]);
    expect(queue).toHaveLength(3);
  });
});
