import { describe, expect, it } from "vitest";

import {
  MAX_INGEST_PRESIGN_BYTES,
  PresignRequestSchema,
  ReferenceSchema,
  ShareIngestPayloadSchema,
  toPublicReference,
} from "../src/index.js";

describe("Reference & Share Ingest Schemas", () => {
  it("returns null when projecting a private reference", () => {
    const privateRef = ReferenceSchema.parse({
      id: "ref-1",
      url: "https://example.com/article",
      title: "Private Read",
      source: "mobile-share",
      visibility: "private",
      createdAt: "2026-12-09T12:00:00Z",
      updatedAt: "2026-12-09T12:00:00Z",
    });

    expect(toPublicReference(privateRef)).toBeNull();
  });

  it("projects public reference while omitting private readState", () => {
    const publicRef = ReferenceSchema.parse({
      id: "ref-2",
      url: "https://example.com/public",
      title: "Public Read",
      source: "studio",
      readState: "reading",
      visibility: "public",
      createdAt: "2026-12-09T12:00:00Z",
      updatedAt: "2026-12-09T12:00:00Z",
    });

    const projected = toPublicReference(publicRef);

    expect(projected).not.toBeNull();
    expect(projected?.visibility).toBe("public");
    expect("readState" in (projected ?? {})).toBe(false);
  });

  it("rejects empty share ingest payloads with no url, text, or mediaKeys", () => {
    const empty = ShareIngestPayloadSchema.safeParse({
      title: "Empty Share",
      sharedAt: "2026-12-09T12:00:00Z",
    });

    expect(empty.success).toBe(false);
  });

  it("enforces max upload size on PresignRequestSchema", () => {
    const oversized = PresignRequestSchema.safeParse({
      filename: "video.mp4",
      contentType: "video/mp4",
      contentLength: MAX_INGEST_PRESIGN_BYTES + 1,
    });

    expect(oversized.success).toBe(false);
  });
});
