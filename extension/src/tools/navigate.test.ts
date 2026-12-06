import { describe, expect, it } from "vitest";
import { isAllowedHttpUrl } from "./navigate";

describe("isAllowedHttpUrl", () => {
  it("allows http and https urls", () => {
    expect(isAllowedHttpUrl("https://github.com")).toBe(true);
    expect(isAllowedHttpUrl("http://127.0.0.1:8787")).toBe(true);
  });

  it("rejects dangerous or malformed urls", () => {
    expect(isAllowedHttpUrl("javascript:alert(1)")).toBe(false);
    expect(isAllowedHttpUrl("data:text/html,hi")).toBe(false);
    expect(isAllowedHttpUrl("chrome://extensions")).toBe(false);
    expect(isAllowedHttpUrl("not a url")).toBe(false);
  });
});
