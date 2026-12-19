import { expect, type Page, test } from "@playwright/test";

// 0.8: detail charts, one-table containers, settings menu, Security and
// Log viewer pages, host summary on the Logs page.

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

test("server charts open a detail panel", async ({ page }) => {
  await signIn(page);
  await page.locator("tbody a").first().click();
  await expect(page.getByText("CPU usage")).toBeVisible();
  await page.getByRole("button", { name: "CPU usage: more charts" }).click();
  const sheet = page.getByRole("dialog", { name: "CPU" });
  await expect(sheet).toBeVisible();
  // A fresh hub has no full minute of detail yet: either the charts or the note.
  await expect(sheet.getByText(/CPU time breakdown|No detail data yet/)).toBeVisible();
  await sheet.getByLabel("Time range").selectOption("7d");
  await page.keyboard.press("Escape");
  await expect(sheet).toHaveCount(0);
});

test("server menu pauses and resumes; layout as tabs", async ({ page }) => {
  await signIn(page);
  await page.locator("tbody a").first().click();
  await page.getByRole("button", { name: "Server actions" }).click();
  await page.getByRole("menuitem", { name: "Pause" }).click();
  await expect(page.getByText("This server is paused")).toBeVisible();
  await page.getByRole("button", { name: "Server actions" }).click();
  await page.getByRole("menuitem", { name: "Resume" }).click();
  await expect(page.getByText("This server is paused")).toHaveCount(0);

  await page.getByRole("button", { name: "Chart layout" }).click();
  await page.getByRole("menuitemradio", { name: "Tabs" }).click();
  await page.keyboard.press("Escape");
  await page.getByRole("tab", { name: "Memory", exact: true }).click();
  await expect(page.getByRole("tabpanel").getByRole("heading", { name: "Memory", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Chart layout" }).click();
  await page.getByRole("menuitemradio", { name: "All charts" }).click();
  await page.keyboard.press("Escape");
});

test("containers as one sortable table", async ({ page }) => {
  await signIn(page);
  await page.goto("/containers");
  await page.getByRole("button", { name: "One table" }).click();
  const table = page.getByRole("table");
  await expect(table.getByRole("columnheader", { name: "Server" })).toBeVisible();
  await table.getByRole("button", { name: "CPU" }).click();
  await expect(table.getByRole("columnheader", { name: "CPU" })).toHaveAttribute("aria-sort", "descending");
  await page.reload();
  await expect(page.getByRole("button", { name: "One table" })).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("button", { name: "By server" }).click();
});

test("settings: grouped menu, security overview, log viewer preview", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings");
  const nav = page.getByRole("navigation", { name: "Settings" });
  await expect(nav.getByText("This hub")).toBeVisible();
  await nav.getByRole("button", { name: "Security" }).click();
  await expect(page.getByText("Login is always on")).toBeVisible();
  await expect(page.getByText(/uses? two-factor sign-in/)).toBeVisible();

  await nav.getByRole("button", { name: "Log viewer" }).click();
  const preview = page.getByLabel("Preview");
  await expect(preview).toContainText("server listening on :8080");
  await page.getByRole("switch", { name: /Fold repeated lines/ }).click();
  await expect(preview).toContainText("×3");
  await page.getByRole("radio", { name: "12-hour" }).click();
  await expect(preview.locator("time").first()).toContainText(/AM|PM/);
  // Back to the defaults for the other tests.
  await page.getByRole("switch", { name: /Fold repeated lines/ }).click();
  await page.getByRole("radio", { name: "24-hour" }).click();
});

test("logs: a server's name opens its summary", async ({ page }) => {
  await signIn(page);
  await page.goto("/logs");
  const list = page.getByRole("complementary", { name: "Containers" });
  await list.locator('button[title^="Summary of"]').first().click();
  await expect(page.getByText("Open the server page")).toBeVisible();
  await expect(page.getByText(/containers · \d+ running/)).toBeVisible();
});

test("the account menu signs out", async ({ page }) => {
  await signIn(page);
  await page.getByRole("button", { name: /^Account menu for / }).click();
  await expect(page.getByRole("menu")).toContainText("Signed in as admin");
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sign in to Mindon" })).toBeVisible();
});
