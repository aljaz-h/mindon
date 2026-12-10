import { describe, expect, it } from "vitest";
import { fuzzy } from "./fuzzy";

describe("fuzzy", () => {
  it("matches characters in order", () => {
    expect(fuzzy("immich-server", "imsrv")).toBe(true);
    expect(fuzzy("postgres", "pgs")).toBe(true);
    expect(fuzzy("caddy", "yc")).toBe(false);
  });
});
