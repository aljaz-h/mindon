import { afterEach, describe, expect, it } from "vitest";
import { addCatalog, setLocale, t } from ".";

afterEach(() => setLocale("en"));

describe("t", () => {
  it("fills placeholders and picks plural forms", () => {
    expect(t("nav.update", { version: "0.6.0" })).toBe("Mindon 0.6.0 is available");
    expect(t("twofa.recoveryLeft", { count: 1 })).toBe("1 recovery code left");
    expect(t("twofa.recoveryLeft", { count: 7 })).toBe("7 recovery codes left");
  });
  it("falls back to English for missing keys and unknown locales", () => {
    addCatalog("de", { "nav.overview": "Übersicht" });
    setLocale("de");
    expect(t("nav.overview")).toBe("Übersicht");
    expect(t("nav.servers")).toBe("Servers");
    setLocale("xx");
    expect(t("nav.overview")).toBe("Dashboard");
  });
});
