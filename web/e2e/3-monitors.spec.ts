import { expect, type Page, test } from "@playwright/test";

// Uses the hub itself as the site under test, and its own push URL as the
// webhook target, so no outside network is needed.
test.describe.configure({ mode: "serial" });

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

test("HTTP monitor, push monitor, webhook channel and a public status page", async ({ page, browser, baseURL }) => {
  test.setTimeout(90_000);
  await signIn(page);
  await page.keyboard.press("g");
  await page.keyboard.press("m");
  await expect(page.getByRole("heading", { name: "Monitors" })).toBeVisible();
  await expect(page.getByText("No monitors yet")).toBeVisible();

  // An HTTP check against the hub's health endpoint.
  await page.getByRole("button", { name: "Add your first monitor" }).click();
  await page.getByRole("button", { name: /^HTTP\(S\)/ }).click();
  await page.getByLabel("URL").fill(`${baseURL}/api/health`);
  await page.getByLabel("Name", { exact: true }).fill("Hub health");
  await page.getByRole("button", { name: "Test" }).click();
  await expect(page.getByRole("status").filter({ hasText: /^Up:/ })).toBeVisible({ timeout: 15_000 });
  await page.getByRole("button", { name: "Create monitor" }).click();
  await expect(page.getByRole("heading", { name: "Hub health" })).toBeVisible();
  await expect(page.getByText("Up", { exact: true }).first()).toBeVisible({ timeout: 20_000 });

  // A push monitor: waits for a heartbeat.
  await page.goto("/monitors");
  await page.getByRole("button", { name: "Add monitor" }).click();
  await page.getByRole("button", { name: /^Push/ }).click();
  await page.getByLabel("Name", { exact: true }).fill("Nightly job");
  await page.getByRole("button", { name: "Create monitor" }).click();
  await expect(page.getByRole("heading", { name: "Nightly job" })).toBeVisible();
  const curl = await page.locator("code", { hasText: "curl" }).innerText();
  const pushURL = curl.match(/"([^"]+)"/)![1];
  expect(pushURL).toContain("/push/");

  // A webhook channel pointed at that push URL: its test message is the push.
  await page.goto("/settings?tab=notifications");
  await page.getByRole("button", { name: "Add channel" }).click();
  await page.getByRole("radio", { name: "Webhook" }).click();
  await page.getByLabel("Name").fill("Self");
  await page.getByLabel("URL").fill(pushURL);
  await page.getByRole("button", { name: "Send test" }).click();
  await expect(page.getByText("Test sent")).toBeVisible({ timeout: 15_000 });
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Self", { exact: true })).toBeVisible();

  await page.goto("/monitors");
  const row = page.getByRole("row", { name: /Nightly job/ });
  await expect(row).toContainText("Up", { timeout: 10_000 });

  // A status page with both monitors, published and viewed signed out.
  await page.goto("/status-pages");
  await page.getByRole("button", { name: "Create a status page" }).click();
  await page.getByLabel("Title").fill("Acme status");
  await page.getByRole("button", { name: "Create draft" }).click();
  await expect(page.getByRole("heading", { name: "Acme status" })).toBeVisible();
  await page.getByText("Published: anyone with the link can see it").click();
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByRole("button", { name: "Saved" })).toBeVisible();

  const anon = await browser.newPage();
  await anon.goto("/status/acme-status");
  await expect(anon.getByRole("heading", { name: "Acme status" })).toBeVisible();
  await expect(anon.getByText("All systems operational")).toBeVisible();
  await expect(anon.getByText("Hub health")).toBeVisible();
  await expect(anon.getByText("Nightly job")).toBeVisible();
  // Targets and error messages stay private.
  await expect(anon.locator("body")).not.toContainText("/api/health");
  await anon.close();
});
