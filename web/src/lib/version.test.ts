import { describe, expect, it } from "vitest";
import { newer } from "./version";

describe("newer", () => {
  it("orders releases", () => {
    expect(newer("0.5.0", "0.4.0")).toBe(true);
    expect(newer("0.5.0", "0.5.0-dev")).toBe(true);
    expect(newer("0.5.0-dev", "0.5.0")).toBe(false);
    expect(newer("0.10.0", "0.9.9")).toBe(true);
    expect(newer("0.5.0", "0.5.0 · built-in")).toBe(false);
  });
});
