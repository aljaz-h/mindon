import { describe, expect, it } from "vitest";
import { deviceName, pushProblem } from "./push";

const win = (o: { secure?: boolean; ua?: string; touch?: number; push?: boolean }) =>
  ({
    isSecureContext: o.secure ?? true,
    navigator: { userAgent: o.ua ?? "", maxTouchPoints: o.touch ?? 0, ...(o.push ? { serviceWorker: {} } : {}) },
    ...(o.push ? { PushManager: {}, Notification: {} } : {}),
  }) as unknown as Window & typeof globalThis;

describe("push", () => {
  it("says why push can't work", () => {
    expect(pushProblem(win({ secure: false, push: true }))).toBe("insecure");
    expect(pushProblem(win({ push: true }))).toBe("");
    expect(pushProblem(win({ ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)" }))).toBe("ios");
    expect(pushProblem(win({ ua: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", touch: 5 }))).toBe("ios");
    expect(pushProblem(win({ ua: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)" }))).toBe("unsupported");
  });
  it("names devices", () => {
    expect(deviceName("Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/143.0 Mobile Safari/537.36")).toBe("Chrome on Android");
    expect(deviceName("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605 Version/18.0 Safari/604")).toBe("Safari on iPhone");
    expect(deviceName("Mozilla/5.0 (Windows NT 10.0) Chrome/143.0 Safari/537.36 Edg/143.0")).toBe("Edge on Windows");
  });
});
