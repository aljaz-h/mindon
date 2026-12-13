import { expect, test } from "@playwright/test";

// Fresh hub with the local agent on: first run creates the admin and lands on
// the overview with this machine already listed.
test.describe.configure({ mode: "serial" });

test("first run: create admin, see the local host", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Welcome to Mindon" })).toBeVisible();
  // scripts/e2e.sh sets MINDON_SETUP_CODE; a real install prints a random one.
  await page.getByLabel("Setup code").fill("wrong-code");
  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page.getByRole("alert")).toContainText("wrong setup code");
  await page.getByLabel("Setup code").fill("E2E-SETUP-CODE");
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  // Local host shows up with live metrics within 15 seconds.
  await expect(page.getByRole("meter").first()).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText("All agents connected")).toBeVisible();
});

test("sign out and back in", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin");
  await page.getByLabel("Password").fill("wrong-password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toContainText("wrong username or password");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
});

test("server detail shows charts and the add-server dialog creates a token", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("tbody a").first().click();
  await expect(page.getByText("CPU usage")).toBeVisible();
  await page.getByRole("button", { name: "1h" }).click();
  await expect(page.getByRole("button", { name: "1h" })).toHaveAttribute("aria-pressed", "true");

  await page.getByRole("link", { name: "Overview", exact: true }).click();
  await page.getByRole("button", { name: "Add server" }).click();
  await page.getByLabel("Name").fill("e2e-box");
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByText("Waiting for the agent…")).toBeVisible();
  await expect(page.locator("pre")).toContainText("TOKEN: mdn_");
  await page.getByRole("tab", { name: "One-liner" }).click();
  await expect(page.locator("pre:visible")).toContainText("install.sh");
  // Cancelling removes the pending server again.
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByText("e2e-box")).toHaveCount(0);
});
