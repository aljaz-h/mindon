import { describe, expect, it } from "vitest";
import { fuzzy, fuzzyScore } from "./fuzzy";

describe("fuzzy", () => {
  it("matches characters in order", () => {
    expect(fuzzy("immich-server", "imsrv")).toBe(true);
    expect(fuzzy("postgres", "pgs")).toBe(true);
    expect(fuzzy("caddy", "yc")).toBe(false);
  });
});

describe("fuzzyScore", () => {
  it("ranks exact, word-start, substring, then scattered matches", () => {
    const s = (t: string) => fuzzyScore(t, "api");
    expect(s("api")).toBe(0);
    expect(s("my-api")).toBe(0);
    expect(s("rapid")!).toBeGreaterThan(0);
    expect(s("rapid")!).toBeLessThan(s("a-p-i")!);
    expect(s("whisper")).toBeNull();
  });
});
