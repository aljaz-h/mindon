import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";

// Every main page against axe-core's WCAG 2.1 A and AA rules: contrast,
// labels, roles and names.

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

async function check(page: Page, where: string) {
  const { violations } = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  const found = violations.flatMap((v) => v.nodes.slice(0, 5).map((n) => `${v.id}: ${n.target.join(" ")} (${n.any[0]?.message ?? v.help})`));
  expect.soft(found, where).toEqual([]);
}

test("the sign-in page is accessible", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  await check(page, "sign-in");
});

test("the main pages are accessible", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page);
  await check(page, "/");
  for (const path of ["/servers", "/containers", "/logs", "/monitors", "/incidents", "/updates", "/status-pages"]) {
    await page.goto(path);
    await expect(page.getByRole("heading").first()).toBeVisible();
    await page.waitForTimeout(500);
    await check(page, path);
  }
  await page.goto("/servers");
  await page.locator('a[href^="/servers/"]').first().click();
  await expect(page.getByText("CPU usage").first()).toBeVisible();
  await check(page, "server");
});

test("settings are accessible", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page);
  for (const tab of ["account", "security", "users", "notifications", "logviewer", "logs", "updates", "backups", "agents", "audit", "about"]) {
    await page.goto(`/settings?tab=${tab}`);
    await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();
    await page.waitForTimeout(400);
    await check(page, `settings ${tab}`);
  }
});

test("push and more services in the notification settings", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings?tab=notifications");
  await expect(page.getByRole("heading", { name: "Push on this device" })).toBeVisible();
  await page.getByRole("button", { name: "Add channel" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("radio", { name: "More services" }).click();
  await dialog.getByLabel("Name").fill("Work chat");
  await dialog.getByLabel("Service URL").fill("logger://");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toContainText("not a notification service");
  await dialog.getByLabel("Service URL").fill("");
  await dialog.getByRole("combobox", { name: "Service" }).selectOption("Mattermost");
  await expect(dialog.getByLabel("Service URL")).toHaveValue("mattermost://mattermost.example.com/TOKEN");
  await dialog.getByLabel("Service URL").fill("mattermost://127.0.0.1:9/supersecrettoken?disabletls=yes");
  await check(page, "channel dialog");
  await dialog.getByRole("button", { name: "Send test" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible({ timeout: 20_000 });
  await expect(dialog.getByRole("alert")).not.toContainText("supersecrettoken");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Work chat", { exact: true })).toBeVisible();
  // The hub serves the worker that shows pushes, always fresh.
  const sw = await page.request.get("/sw.js");
  expect(sw.headers()["content-type"]).toContain("javascript");
  expect(sw.headers()["cache-control"]).toBe("no-cache");
});
