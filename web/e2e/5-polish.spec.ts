import { createHmac } from "node:crypto";
import { expect, type Page, test } from "@playwright/test";

// Phase 5: users and roles, two-factor sign-in, API keys with /metrics,
// backups and palette actions, in one admin session plus one new user.

/** RFC 6238 code for a base32 secret at a 30 s step. */
function totp(secret: string, step: number) {
  const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret.replace(/ /g, "")) bits += alpha.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", key).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1e6).padStart(6, "0");
}

async function signIn(page: Page, email: string, password: string) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill(email);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

test("admin adds a user who turns on two-factor sign-in", async ({ page, browser }) => {
  await signIn(page, "admin@example.com", "correct-horse");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();

  await page.goto("/settings?tab=users");
  await page.getByRole("button", { name: "Add user" }).click();
  const dialog = page.getByRole("dialog");
  // A username is enough: email is optional.
  await dialog.getByLabel("Username").fill("viewer");
  await dialog.getByLabel("Name", { exact: true }).fill("Viewer");
  await dialog.getByLabel("Role").selectOption("viewer");
  await dialog.getByLabel("Initial password").fill("temporary-pass");
  await expect(dialog.getByLabel(/choose their own password/)).toBeChecked();
  await dialog.getByRole("button", { name: "Add user" }).click();
  await expect(page.getByText("viewer · never signed in")).toBeVisible();
  await expect(page.getByText("temporary password")).toBeVisible();

  // The new user signs in and must choose their own password first.
  const other = await (await browser.newContext()).newPage();
  await signIn(other, "viewer", "temporary-pass");
  await expect(other.getByRole("heading", { name: "Choose a new password" })).toBeVisible();
  await other.getByLabel("Temporary password").fill("temporary-pass");
  await other.getByLabel(/^New password/).fill("viewer-password");
  await other.getByLabel("Repeat new password").fill("viewer-password");
  await other.getByRole("button", { name: "Save and continue" }).click();

  // Then sees no admin tabs, and enrols an authenticator.
  await expect(other.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await other.goto("/settings");
  await expect(other.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: "Users" })).toHaveCount(0);
  await expect(other.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: "Security" })).toHaveCount(0);
  await other.getByRole("button", { name: "Turn on" }).click();
  const secret = (await other.locator("p.break-all.font-mono").innerText()).replace(/ /g, "");
  const step = Math.floor(Date.now() / 30000);
  await other.getByLabel("Code").fill(totp(secret, step - 1));
  await other.getByRole("dialog").getByRole("button", { name: "Turn on" }).click();
  await expect(other.getByRole("heading", { name: "Save your recovery codes" })).toBeVisible();
  await expect(other.locator("ul[aria-label='Save your recovery codes'] li")).toHaveCount(10);
  await other.getByRole("button", { name: "I saved them" }).click();
  await expect(other.getByText("10 recovery codes left")).toBeVisible();

  // Signing in again asks for a code; a used step is refused.
  await other.getByRole("button", { name: "Sign out" }).click();
  await expect(other.getByRole("button", { name: "Sign in" })).toBeVisible();
  await signIn(other, "viewer", "viewer-password");
  await expect(other.getByRole("heading", { name: "Two-factor sign-in" })).toBeVisible();
  await other.getByLabel("Code").fill(totp(secret, step - 1));
  await other.getByRole("button", { name: "Verify" }).click();
  await expect(other.getByRole("alert")).toBeVisible();
  await other.getByLabel("Code").fill(totp(secret, step));
  await other.getByRole("button", { name: "Verify" }).click();
  await expect(other.getByRole("heading", { name: "Dashboard" })).toBeVisible();

  // The admin sees the badge.
  await page.reload();
  await expect(page.getByText("2FA")).toBeVisible();
});

test("an API key reads /metrics and the OpenAPI spec", async ({ page, request }) => {
  await signIn(page, "admin@example.com", "correct-horse");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await page.goto("/settings?tab=api");
  await page.getByRole("button", { name: "New key" }).click();
  await page.getByLabel("Name").fill("Prometheus");
  await page.getByLabel("Role").selectOption("viewer");
  await page.getByRole("button", { name: "Create key" }).click();
  const token = await page.getByTestId("new-api-key").innerText();
  expect(token).toMatch(/^mdk_/);
  await page.getByRole("button", { name: "Close" }).click();
  await expect(page.getByText("Prometheus", { exact: true })).toBeVisible();

  const anon = await request.get("/metrics");
  expect(anon.status()).toBe(401);
  const metrics = await request.get("/metrics", { headers: { Authorization: `Bearer ${token}` } });
  expect(metrics.status()).toBe(200);
  expect(await metrics.text()).toContain("mindon_build_info{");

  // A viewer key can read but not write, and never needs a CSRF token.
  const monitors = await request.get("/api/monitors", { headers: { Authorization: `Bearer ${token}` } });
  expect(monitors.status()).toBe(200);
  const write = await request.post("/api/monitors", { headers: { Authorization: `Bearer ${token}` }, data: { name: "x", type: "tcp" } });
  expect(write.status()).toBe(403);

  const spec = await request.get("/api/openapi.json");
  expect((await spec.json()).openapi).toMatch(/^3\./);
});

test("back up now and run actions from the palette", async ({ page }) => {
  await signIn(page, "admin@example.com", "correct-horse");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await page.goto("/settings?tab=backups");
  await page.getByRole("button", { name: "Back up now" }).click();
  await expect(page.getByText(/mindon-\d{8}-\d{6}\.db\.gz · /)).toBeVisible();

  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download backup" }).click();
  expect((await download).suggestedFilename()).toMatch(/^mindon-\d{8}-\d{6}\.db\.gz$/);

  // ⌘K: "add monitor" opens the new-monitor form.
  await page.keyboard.press("Control+k");
  await page.getByPlaceholder("Jump anywhere or run an action…").fill("add monitor");
  await page.getByRole("option", { name: "Add monitor" }).click();
  await expect(page).toHaveURL(/\/monitors/);
  await expect(page.getByRole("heading", { name: "New monitor" })).toBeVisible();
});
