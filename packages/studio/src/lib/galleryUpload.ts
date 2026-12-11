import { isHeicFile } from "../api/client.js";

export const MAX_GALLERY_UPLOAD_BYTES = 25 * 1024 * 1024;

const FALLBACK_IMAGE_EXTENSIONS = [
  ".jpg",
  ".jpeg",
  ".png",
  ".webp",
  ".gif",
  ".svg",
  ".avif",
  ".heic",
  ".heif",
  ".hif",
] as const;

export interface UploadCandidate {
  readonly name: string;
  readonly size: number;
  readonly type: string;
}

export type GalleryFileValidation =
  | { readonly valid: true }
  | { readonly valid: false; readonly reason: string };

/** Return whether a file is an accepted image format by MIME type or HEIC/image extension. */
export function isSupportedGalleryImageFile(file: UploadCandidate): boolean {
  const baseMime = file.type.split(";")[0]?.trim().toLowerCase() ?? "";

  if (baseMime.startsWith("image/")) {
    return true;
  }

  if (isHeicFile(file.name, file.type)) {
    return true;
  }

  if (baseMime.length > 0 && baseMime !== "application/octet-stream") {
    return false;
  }

  const lowerName = file.name.trim().toLowerCase();

  for (const ext of FALLBACK_IMAGE_EXTENSIONS) {
    if (lowerName.endsWith(ext)) {
      return true;
    }
  }

  return false;
}

/** Validate an image file for non-empty content, supported image MIME/extension, and 25 MiB max size. */
export function validateGalleryUploadFile(file: UploadCandidate): GalleryFileValidation {
  if (file.size <= 0) {
    return { valid: false, reason: "file is empty" };
  }

  if (file.size > MAX_GALLERY_UPLOAD_BYTES) {
    return { valid: false, reason: "exceeds 25 MiB limit" };
  }

  if (!isSupportedGalleryImageFile(file)) {
    return { valid: false, reason: "unsupported file type" };
  }

  return { valid: true };
}

/** Remove an item with the matching ID from an upload queue list without mutating the input array. */
export function removeQueuedUploadById<T extends { readonly id: string }>(
  items: readonly T[],
  id: string,
): T[] {
  const kept: T[] = [];

  for (const item of items) {
    if (item.id !== id) {
      kept.push(item);
    }
  }

  return kept;
}
