import { describe, expect, it } from "vitest";
import { foldRepeats, readableJSON } from "./logPrefs";

const e = (msg: string, cont: string[] = [], level = "info") => ({ msg, cont, level });

describe("log view helpers", () => {
  it("folds the same line in a row, keeping the last and a count", () => {
    const out = foldRepeats([e("ping"), e("ping"), e("ping"), e("pong"), e("ping"), e("trace", ["  at x"]), e("trace", ["  at x"])]);
    expect(out.map((x) => [x.msg, x.repeat ?? 1])).toEqual([
      ["ping", 3],
      ["pong", 1],
      ["ping", 1],
      ["trace", 1],
      ["trace", 1],
    ]);
  });

  it("does not fold lines of different levels", () => {
    expect(foldRepeats([e("x", [], "info"), e("x", [], "error")])).toHaveLength(2);
  });

  it("leads a JSON line with its message", () => {
    expect(readableJSON('{"time":"2026-12-18T21:35:39Z","level":"info","msg":"GET done","path":"/api","status":200}')).toEqual({
      lead: "GET done",
      fields: [
        ["path", "/api"],
        ["status", "200"],
      ],
    });
    expect(readableJSON("plain text")).toBeNull();
    expect(readableJSON('{"no":"message"}')).toBeNull();
    expect(readableJSON("{broken")).toBeNull();
  });
});
