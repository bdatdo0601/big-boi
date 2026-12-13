import { describe, expect, it } from "vitest";

import { resolveAllowedParentOrigin, safeHttpUrl } from "../src/lib/safeUrl.js";

describe("safeUrl helpers", () => {
  it("accepts only http: and https: URLs and rejects unsafe or malformed values", () => {
    expect(safeHttpUrl("https://fleet.example.com/channel/general")).toBe(
      "https://fleet.example.com/channel/general",
    );
    expect(safeHttpUrl("  http://localhost:8080/assistant  ")).toBe(
      "http://localhost:8080/assistant",
    );
    expect(safeHttpUrl("javascript:alert(1)")).toBeNull();
    expect(safeHttpUrl("data:text/html,<script>alert(1)</script>")).toBeNull();
    expect(safeHttpUrl("vbscript:msgbox(1)")).toBeNull();
    expect(safeHttpUrl("file:///etc/passwd")).toBeNull();
    expect(safeHttpUrl("")).toBeNull();
    expect(safeHttpUrl("   ")).toBeNull();
    expect(safeHttpUrl("not a url")).toBeNull();
    expect(safeHttpUrl(undefined)).toBeNull();
  });

  it("resolves only allowed parent origins from document.referrer", () => {
    const isAllowed = (origin: string): boolean =>
      origin === "https://example.com" || origin === "http://localhost:4321";

    expect(resolveAllowedParentOrigin("https://example.com/posts/hello", isAllowed)).toBe(
      "https://example.com",
    );
    expect(resolveAllowedParentOrigin("http://localhost:4321/preview", isAllowed)).toBe(
      "http://localhost:4321",
    );
    expect(resolveAllowedParentOrigin("https://evil.example.com/phish", isAllowed)).toBeNull();
    expect(resolveAllowedParentOrigin("", isAllowed)).toBeNull();
    expect(resolveAllowedParentOrigin("not-a-url", isAllowed)).toBeNull();
  });
});
