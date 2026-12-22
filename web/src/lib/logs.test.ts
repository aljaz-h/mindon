import { describe, expect, it } from "vitest";
import { compileFilter, highlightParts, LogBuffer, prettyJSON, toLogFile, type WireLine } from "./logs";

const ln = (ts: number, m: string, l: WireLine["l"] = "info", s: WireLine["s"] = "out"): WireLine => ({ ts, m, l, s });

describe("LogBuffer", () => {
  it("groups stack traces under the line that started them", () => {
    const b = new LogBuffer();
    b.add([
      ln(1000, "FATAL: JavaScript heap out of memory", "error", "err"),
      ln(1001, "    at Thumbnailer.render (src/jobs/thumbs.ts:88:17)", "error", "err"),
      ln(1001, "    at async Promise.all (index 212)", "error", "err"),
      ln(1500, "listening on :8080"),
    ]);
    expect(b.entries).toHaveLength(2);
    expect(b.entries[0].cont).toHaveLength(2);
    expect(b.counts.error).toBe(1);
    expect(b.counts.info).toBe(1);
    expect(b.total).toBe(4);
  });

  it("keeps a Python traceback together including its last line", () => {
    const b = new LogBuffer();
    b.add([
      ln(1, "processing job 7"),
      ln(2, "Traceback (most recent call last):", "error", "err"),
      ln(2, '  File "app.py", line 3, in <module>', "error", "err"),
      ln(2, "ValueError: bad input", "error", "err"),
      ln(3, "next line", "error", "err"),
    ]);
    expect(b.entries.map((e) => e.msg)).toEqual(["processing job 7", "Traceback (most recent call last):", "next line"]);
    expect(b.entries[1].cont).toEqual(['  File "app.py", line 3, in <module>', "ValueError: bad input"]);
  });

  it("does not group lines far apart in time or across streams", () => {
    const b = new LogBuffer();
    const col = new LogBuffer();
    col.add([{ ...ln(0, "boom"), c: "\x1b[31mboom" }, ln(1, "  at a"), { ...ln(2, "  at b"), c: "\x1b[90m  at b" }]);
    expect(col.entries[0].color).toBe("\x1b[31mboom");
    expect(col.entries[0].contColor).toEqual({ 1: "\x1b[90m  at b" });
    b.add([ln(0, "a"), ln(5000, "  indented later"), ln(5001, "  other stream", "info", "err")]);
    expect(b.entries).toHaveLength(3);
  });

  it("trims old entries and keeps counts right", () => {
    const b = new LogBuffer(100);
    const lines: WireLine[] = [];
    for (let i = 0; i < 150; i++) lines.push(ln(i * 10_000, `line ${i}`, i % 2 ? "warn" : "info"));
    b.add(lines);
    expect(b.entries.length).toBeLessThanOrEqual(100);
    expect(b.counts.warn + b.counts.info).toBe(b.entries.length);
    expect(b.entries[b.entries.length - 1].msg).toBe("line 149");
  });
});

describe("filters", () => {
  const b = new LogBuffer();
  b.add([ln(0, "GET /v1/photos 200"), ln(10_000, "request timeout after 30000ms", "error"), ln(20_000, "cache miss", "debug")]);
  it("matches plain text case-insensitively", () => {
    const f = compileFilter({ text: "TIMEOUT", regex: false, levels: null, stream: "all" });
    expect(b.entries.filter(f.test).map((e) => e.level)).toEqual(["error"]);
  });
  it("treats regex characters literally in plain mode", () => {
    expect(b.entries.filter(compileFilter({ text: "/v1/photos", regex: false, levels: null, stream: "all" }).test)).toHaveLength(1);
    expect(b.entries.filter(compileFilter({ text: ".*", regex: false, levels: null, stream: "all" }).test)).toHaveLength(0);
  });
  it("supports regex and reports invalid ones", () => {
    expect(b.entries.filter(compileFilter({ text: "\\d{5}ms", regex: true, levels: null, stream: "all" }).test)).toHaveLength(1);
    expect(compileFilter({ text: "(", regex: true, levels: null, stream: "all" }).error).toBeTruthy();
    // Several levels at once, and one stream.
    const errs = compileFilter({ text: "", regex: false, levels: ["error", "fatal"], stream: "all" });
    expect(b.entries.filter(errs.test).every((e) => e.level === "error" || e.level === "fatal")).toBe(true);
    const stderr = compileFilter({ text: "", regex: false, levels: null, stream: "err" });
    expect(b.entries.filter(stderr.test).every((e) => e.stream === "err")).toBe(true);
  });
  it("filters by level", () => {
    expect(b.entries.filter(compileFilter({ text: "", regex: false, levels: ["debug"], stream: "all" }).test)).toHaveLength(1);
  });
  it("highlights matches", () => {
    expect(highlightParts("a timeout b timeout", /timeout/gi)).toEqual([
      { text: "a ", hit: false },
      { text: "timeout", hit: true },
      { text: " b ", hit: false },
      { text: "timeout", hit: true },
    ]);
  });
});

describe("formatting", () => {
  it("pretty prints JSON only", () => {
    expect(prettyJSON('{"a":1}')).toBe('{\n  "a": 1\n}');
    expect(prettyJSON("{not json}")).toBeNull();
    expect(prettyJSON("plain")).toBeNull();
  });
  it("writes a .log file with continuation lines", () => {
    const b = new LogBuffer();
    b.add([ln(0, "boom", "error", "err"), ln(1, "  at x", "error", "err")]);
    expect(toLogFile(b.entries)).toBe("1970-01-01T00:00:00.000Z err boom\n  at x\n");
  });
});
