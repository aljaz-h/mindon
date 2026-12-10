import { describe, expect, it } from "vitest";
import { bytes, level, maxDiskPct, mbps, rate, shortDuration, shortKernel, shortOS, tempLevel } from "./format";

describe("format", () => {
  it("formats bytes", () => {
    expect(bytes(0)).toBe("0 B");
    expect(bytes(640 * 2 ** 20)).toBe("640 MB");
    expect(bytes(1.9 * 2 ** 30)).toBe("1.9 GB");
    expect(bytes(null)).toBe("—");
  });
  it("formats rates in decimal MB/s", () => {
    expect(rate(4.1e6)).toBe("4.1 MB/s");
    expect(rate(12_000)).toBe("12 KB/s");
    expect(mbps(0)).toBe("0");
    expect(mbps(22e6)).toBe("22.0");
  });
  it("uses the spec's meter thresholds", () => {
    expect(level(64)).toBe("ok");
    expect(level(65)).toBe("warn");
    expect(level(85)).toBe("warn");
    expect(level(86)).toBe("bad");
    expect(tempLevel(71)).toBe("warn");
    expect(tempLevel(50)).toBeNull();
  });
  it("shortens durations and OS names", () => {
    expect(shortDuration(31 * 86400)).toBe("31d");
    expect(shortDuration(90)).toBe("1m");
    expect(shortOS("Debian GNU/Linux 12 (bookworm)")).toBe("Debian 12");
    expect(shortKernel("6.1.0-28-amd64")).toBe("6.1");
  });
  it("finds the fullest disk", () => {
    expect(maxDiskPct([{ used: 1, total: 4 }, { used: 3, total: 4 }])).toBe(75);
    expect(maxDiskPct([])).toBeNull();
  });
});
